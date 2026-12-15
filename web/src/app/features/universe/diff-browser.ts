import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, HostListener, Injector, afterNextRender, computed, effect, inject, input, output, signal, untracked } from '@angular/core';
import { Api, ApiError } from '../../core/api.service';
import { Events } from '../../core/events.service';
import { CommentView, CommitView, DiffFilesView, FileContentView, FileView, PatchView } from '../../core/models';
import { Toasts } from '../../core/toast.service';
import { AgoPipe } from '../../shared/ui/ago.pipe';
import { CopyButton } from '../../shared/ui/copy-button';
import { ErrorBox } from '../../shared/ui/error-box';
import { Icon } from '../../shared/ui/icon';
import { Skeleton } from '../../shared/ui/skeleton';
import { CodeComments } from './code-comments';
import { CodeEditor } from './code-editor';
import { CodeLines, Layout, Line } from './code-lines';
import { CommentComposer, CommentThread } from './comment-thread';
import { FileViewer } from './file-view';
import { highlightAll, highlightLine, languageOf } from './highlight';
import { STATUS_MARK, fileTree, numberFile, numberPatch, splitHighlighted } from './patch';

type Loaded = PatchView | { error: string };
type Content = FileContentView | { error: string };
type View = 'files' | 'commits' | 'comments';
/** How the picked file is shown: the diff, the file as it is now, or markdown rendered. */
type Mode = 'diff' | 'raw' | 'rendered';

/** A choice of how to read, kept for the next visit and the next file. */
function remembered<T extends string>(key: string, allowed: readonly T[], fallback: T): T {
  try { const v = localStorage.getItem(key) as T | null; return v && allowed.includes(v) ? v : fallback; } catch { return fallback; }
}
function remember(key: string, value: string): void {
  try { localStorage.setItem(key, value); } catch { /* private mode */ }
}

/** Past this the editor does not offer itself: the server takes no more in one save. */
const EDIT_LIMIT = 512 << 10;

/**
 * One change, read the way a review is: its commits in one tab, its files in
 * another, and the comments left on it in a third. The files are a tree beside
 * a single file, and picking one swaps it in place — the old one stays until
 * the new one has arrived, so nothing collapses, grows or slides under the
 * pointer. It is read again whenever `tick` changes, and when nothing moved
 * nothing is redrawn, so what somebody is reading keeps its place, its
 * selection and its focus.
 *
 * A file is read as a diff (one column, or old and new side by side), as it is
 * now, or — markdown — rendered, and with the Edit switch on it can be changed
 * and saved. Any line of the diff or the file takes a comment for whoever works
 * in the universe, and their answers show up under it.
 */
@Component({
  selector: 'mv-diff-browser',
  imports: [Icon, ErrorBox, Skeleton, CodeLines, CodeEditor, CommentThread, CommentComposer, FileViewer, AgoPipe, CopyButton],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './diff-browser.html',
  styleUrl: './diff-browser.css',
})
export class DiffBrowser {
  readonly multiverse = input.required<string>();
  readonly universe = input.required<string>();
  readonly repo = input.required<string>();
  readonly scope = input.required<string>();
  /** What the repository's row measured the branch against: the files are of the same change. */
  readonly base = input('');
  /** The checkout's folder, which a file's full path starts with. */
  readonly root = input('');
  readonly tick = input(0);
  /** The repositories offered in the expanded toolbar; the parent switches on repoChange. */
  readonly repos = input<string[]>([]);
  readonly repoChange = output<string>();
  /** What to say when nothing changed: the parent's wording for this repository. */
  readonly emptyMessage = input('');
  /** A file was saved: the parent reads the repository's counts again. */
  readonly saved = output<void>();

  private readonly api = inject(Api);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly injector = inject(Injector);
  private readonly destroyRef = inject(DestroyRef);
  private readonly toasts = inject(Toasts);
  protected readonly comments = inject(CodeComments);
  protected readonly readOnly = inject(Events).readOnly;

  protected readonly files = signal<FileView[] | null>(null);
  /** The branch's commits, newest first: what the work says of itself. */
  protected readonly commits = signal<CommitView[]>([]);
  protected readonly error = signal<string | null>(null);
  protected readonly view = signal<View>('files');
  /** The file picked in the tree, marked there at once. */
  protected readonly active = signal<string | null>(null);
  /** The file whose diff is on screen: the picked one once its diff is in. */
  protected readonly shown = signal<string | null>(null);
  protected readonly patches = signal<Record<string, Loaded>>({});
  protected readonly collapsed = signal<ReadonlySet<string>>(new Set());
  protected readonly filter = signal('');
  /** How the file is shown. */
  protected readonly mode = signal<Mode>('diff');
  /** One column or two for a diff; kept, like wrapping, from one visit to the next. */
  protected readonly layout = signal<Layout>(remembered('code-diff-layout', ['unified', 'split'], 'unified'));
  /** Soft-wrap long lines instead of scrolling them sideways. */
  protected readonly wrap = signal(remembered('code-wrap', ['on', 'off'], 'on') === 'on');
  /** Whether the browser is lifted to fill the screen. Kept here so it survives
   * switching repositories — the component is not torn down on a switch, where a
   * parent-owned input would not reach it through the reload. The code tab's
   * "Full view" calls open(); this overlay's own close and Esc clear it. */
  protected readonly expanded = signal(false);
  /** The current content of files, for the raw and rendered modes and the editor; read on demand. */
  protected readonly contents = signal<Record<string, Content>>({});
  /** The width of the file tree, dragged by its edge and kept. */
  protected readonly treeWidth = signal(Number(remembered('code-tree-width', ['200', '240', '280', '320', '360', '400', '440', '480', '520', '560'], '280')));

  /** The Edit switch: the file is shown in an editor while it is on. */
  protected readonly editing = signal(false);
  /** The editor's text, null until the file is in; and the version it began from. */
  protected readonly draft = signal<string | null>(null);
  private readonly draftOf = signal<{ path: string; sha: string; text: string } | null>(null);
  protected readonly saving = signal(false);
  /** A save refused because the file changed meanwhile: what it is now. */
  protected readonly conflict = signal<FileContentView | null>(null);
  protected readonly dirty = computed(() => this.draft() !== null && this.draft() !== this.draftOf()?.text);
  /** The box for a comment on the whole file. */
  protected readonly composeFile = signal(false);
  /** Whether a comment for the universe as a whole, on no file, is being written. */
  protected readonly composeGeneral = signal(false);
  protected readonly generalPlace = { repo: '', path: '' };

  protected readonly mark = STATUS_MARK;
  protected readonly hasCommits = computed(() => this.scope() === 'branch');
  protected readonly navigable = computed(() => (this.files()?.length ?? 0) > 1);
  protected readonly tree = computed(() => fileTree(this.files() ?? [], this.filter().trim(), this.collapsed()));
  protected readonly file = computed(() => this.files()?.find((f) => f.path === this.shown()) ?? null);
  /** The files in the order the tree shows them, which is the order to step through. */
  protected readonly ordered = computed(() =>
    fileTree(this.files() ?? [], '', new Set()).flatMap((r) => (r.kind === 'file' ? [r.file as FileView] : [])));
  protected readonly index = computed(() => this.ordered().findIndex((f) => f.path === this.active()));
  protected readonly fullPath = computed(() => {
    const f = this.file(), root = this.root().replace(/\/+$/, '');
    return f && root ? `${root}/${f.path}` : '';
  });
  protected readonly isMarkdown = computed(() => /\.(md|markdown)$/i.test(this.file()?.path ?? ''));
  /** The shown file's current content, for the raw and rendered modes. */
  protected readonly content = computed<Content | null>(() => { const f = this.file(); return f ? this.contents()[f.path] ?? null : null; });
  protected readonly contentError = computed(() => { const c = this.content(); return c && 'error' in c ? c.error : null; });
  protected readonly fileText = computed(() => { const c = this.content(); return c && !('error' in c) ? c : null; });
  /** A file that is gone, or not text, has nothing to edit. */
  protected readonly editable = computed(() => {
    const f = this.file();
    return !this.readOnly() && !!f && !f.binary && f.status !== 'deleted';
  });

  private readonly language = computed(() => languageOf(this.file()?.path ?? ''));
  protected readonly patch = computed(() => { const f = this.file(); return f ? this.patches()[f.path] : undefined; });
  protected readonly patchError = computed(() => { const p = this.patch(); return p && 'error' in p ? p.error : null; });
  protected readonly patchCut = computed(() => { const p = this.patch(); return !!p && !('error' in p) && !!p.truncated; });
  /** The diff, numbered and coloured line by line (see highlightLine for why by line). */
  protected readonly diffLines = computed<Line[] | null>(() => {
    const p = this.patch();
    if (!p || 'error' in p) return null;
    const lang = this.language();
    // The git header before the first hunk says again what the file bar says;
    // it stays only when there is no hunk, for a change of mode or a rename.
    const all = numberPatch(p.patch);
    const first = all.findIndex((l) => l.kind === 'hunk');
    return all.slice(Math.max(first, 0)).map((l) => ({ ...l, html: l.kind === 'hunk' || l.kind === 'meta' ? null : highlightLine(l.code, lang) }));
  });
  /** The file as it is now, coloured whole and then cut into lines. */
  protected readonly rawLines = computed<Line[] | null>(() => {
    const c = this.fileText();
    if (!c || c.binary) return null;
    const lines = numberFile(c.text);
    const html = highlightAll(c.text, this.language());
    const cut = html === null ? null : splitHighlighted(html);
    return lines.map((l, i) => ({ ...l, html: cut ? cut[i] ?? '' : null }));
  });
  protected readonly fileComments = computed<CommentView[]>(() => {
    const f = this.file();
    return f ? this.comments.of(this.repo(), f.path) : [];
  });
  protected readonly openByFile = computed(() => this.comments.openByFile(this.repo()));
  /** The repository's comments and the general ones (on no file), open first, for the Comments tab. */
  protected readonly repoComments = computed(() => {
    const list = [...this.comments.of(''), ...this.comments.of(this.repo())];
    return [...list.filter((c) => !c.resolved), ...list.filter((c) => c.resolved)];
  });
  protected readonly openCount = computed(() => this.repoComments().filter((c) => !c.resolved).length);

  private sig = '';
  private busy = false;
  private again = false;
  private dragFrom: { x: number; w: number } | null = null;

  /**
   * The tree and the file keep one size, the rest of the window, and scroll
   * inside it: a short file does not shrink the view, nor a long one push the
   * tree away. Only where there is room for it; otherwise the page scrolls.
   */
  protected readonly fill = signal(false);

  private measureFill(): void {
    const el = this.host.nativeElement;
    const top = el.getBoundingClientRect().top + window.scrollY;
    const room = window.innerHeight - top - 14;
    const fits = window.innerHeight >= 560 && el.clientWidth >= 760 && room >= 360;
    this.fill.set(fits);
    el.style.setProperty('--fill', `${Math.floor(room)}px`);
  }

  constructor() {
    afterNextRender(() => {
      const measure = () => this.measureFill();
      measure();
      // What is above it changes height (the tabs wrap, a header folds): look again.
      const ro = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(measure);
      const above = this.host.nativeElement.closest('mv-universe-page') ?? this.host.nativeElement.parentElement;
      if (ro && above) ro.observe(above);
      if (ro) ro.observe(this.host.nativeElement);
      window.addEventListener('resize', measure);
      this.destroyRef.onDestroy(() => { ro?.disconnect(); window.removeEventListener('resize', measure); });
    });
    // A suggestion applied from a comment rewrote a file: read it again, as after a save.
    effect(() => {
      const ch = this.comments.fileChanged();
      if (!ch) return;
      untracked(() => {
        if (ch.repo !== this.repo()) return;
        this.patches.update((p) => { const n = { ...p }; delete n[ch.path]; return n; });
        if (this.shown() === ch.path) { void this.fetchPatch(ch.path); void this.ensureContent(true); }
        else this.contents.update((c) => { const n = { ...c }; delete n[ch.path]; return n; });
        void this.load();
        this.saved.emit();
      });
    });
    // Another change is a fresh start.
    effect(() => {
      this.repo(); this.scope();
      untracked(() => {
        this.files.set(null); this.commits.set([]); this.error.set(null); this.sig = '';
        this.collapsed.set(new Set()); this.patches.set({}); this.active.set(null); this.shown.set(null); this.filter.set('');
        this.dropDraft();
        if (!this.hasCommits() && this.view() === 'commits') this.view.set('files');
        void this.load();
      });
    });
    // The same change, read again.
    effect(() => { this.tick(); untracked(() => { if (this.files() !== null) void this.load(); }); });
    // Rendered is markdown's own: a file that is not markdown falls back to raw.
    effect(() => { if (this.mode() === 'rendered' && !this.isMarkdown()) untracked(() => this.mode.set('raw')); });
    // While the browser fills the screen, lock the page behind it so a scroll
    // lands in the overlay and not in the page under it.
    effect(() => {
      const on = this.expanded();
      untracked(() => lockScroll(on));
    });
    // The editor opens on whichever file is shown, once its text is in.
    effect(() => {
      const f = this.file(), on = this.editing(), c = this.fileText();
      untracked(() => {
        if (!on || !f) return;
        if (!c) { void this.ensureContent(); return; }
        if (this.draftOf()?.path !== f.path && c.sha256 && !c.truncated && !c.binary) this.startDraft(f.path, c);
      });
    });
    this.destroyRef.onDestroy(() => lockScroll(false));
    // Unsaved edits are not lost to a closed tab without a question.
    const guard = (e: BeforeUnloadEvent) => { if (this.dirty()) e.preventDefault(); };
    window.addEventListener('beforeunload', guard);
    this.destroyRef.onDestroy(() => window.removeEventListener('beforeunload', guard));
  }

  private params(extra: Record<string, string> = {}) {
    return { multiverse: this.multiverse(), universe: this.universe(), repo: this.repo(), scope: this.scope(), base: this.scope() === 'branch' ? this.base() : '', ...extra };
  }

  private async load(): Promise<void> {
    // One read at a time; one asked for meanwhile waits, and is run when this ends
    // whatever this one finds (an answer for what is no longer shown is dropped).
    if (this.busy) { this.again = true; return; }
    this.busy = true;
    try {
      do {
        this.again = false;
        await this.readOnce();
      } while (this.again);
    } finally {
      this.busy = false;
    }
  }

  private async readOnce(): Promise<void> {
    const mine = [this.repo(), this.scope()];
    try {
      const d = await this.api.get<DiffFilesView>('universe/diff', this.params());
      if (this.repo() !== mine[0] || this.scope() !== mine[1]) return;
      const sig = JSON.stringify(d);
      if (this.files() && sig === this.sig) return;
      this.sig = sig;
      const files = d.files ?? [];
      this.files.set(files);
      this.commits.set(d.commits ?? []);
      this.error.set(null);
      // What was on screen is as old as the list: drop it, and read the file
      // again — the same one if it is still in the change, else the first. The
      // text being edited is the one thing kept: it is somebody's unsaved work.
      this.patches.set({});
      const kept = this.draftOf()?.path;
      this.contents.update((c) => (kept && c[kept] ? { [kept]: c[kept] } : {}));
      const keep = files.find((f) => f.path === this.active())?.path ?? this.ordered()[0]?.path ?? null;
      this.active.set(keep);
      if (!keep) { this.shown.set(null); return; }
      await this.fetchPatch(keep);
      if (this.active() === keep) this.shown.set(keep);
      if (this.mode() !== 'diff' && !this.editing()) void this.ensureContent();
    } catch (e) {
      this.error.set((e as Error).message);
    }
  }

  private async fetchPatch(path: string): Promise<void> {
    const repo = this.repo(), scope = this.scope();
    let got: Loaded;
    try { got = await this.api.get<PatchView>('universe/diff', this.params({ file: path })); }
    catch (e) { got = { error: (e as Error).message }; }
    if (repo === this.repo() && scope === this.scope()) this.patches.update((p) => ({ ...p, [path]: got }));
  }

  /**
   * Show one file. The tree marks it at once; the diff beside it is swapped
   * only once the new one is in, so the pane changes once, at its new size.
   * The page moves only when the top of the diff has been scrolled out of
   * sight, and then straight to it rather than by an animation that would
   * chase a height still settling.
   */
  protected async show(path: string): Promise<void> {
    if (path === this.shown()) return;
    if (!this.leaveDraft()) return;
    this.active.set(path);
    this.composeFile.set(false);
    if (!this.patches()[path]) await this.fetchPatch(path);
    if (path !== this.active()) return;   // something else was picked meanwhile
    this.shown.set(path);
    if (this.mode() !== 'diff' || this.editing()) void this.ensureContent();
    // Once the new diff is drawn, and before it is painted.
    afterNextRender(() => {
      const pane = this.host.nativeElement.querySelector<HTMLElement>('.pane');
      pane?.querySelector<HTMLElement>('.code')?.scrollTo({ left: 0 });
      if (this.expanded() || this.fill()) pane?.scrollTo({ top: 0 });
      const bar = pane?.querySelector<HTMLElement>('.filebar');
      // Only when the bar is stuck, which is when the diff's top is out of sight.
      if (pane && bar && pane.getBoundingClientRect().top < parseFloat(getComputedStyle(bar).top)) pane.scrollIntoView({ block: 'start', behavior: 'auto' });
    }, { injector: this.injector });
  }

  protected step(by: number): void {
    const list = this.ordered(), i = this.index() + by;
    if (i >= 0 && i < list.length) void this.show(list[i].path);
  }

  /** Go to a comment's file and lines, from the Comments tab. */
  protected async jumpTo(c: CommentView): Promise<void> {
    if (!this.files()?.some((f) => f.path === c.path)) {
      this.toasts.show(`${c.path} is not in this change: open it in an editor, or look under another tab`, 'info', 5000);
      return;
    }
    this.view.set('files');
    // A comment on the file as it is now may be on a line the diff does not show.
    if (c.start && c.side !== 'old' && this.mode() === 'diff' && !this.lineInDiff(c)) this.mode.set('raw');
    await this.show(c.path);
    if (this.mode() !== 'diff') await this.ensureContent();
    afterNextRender(() => {
      const box = this.host.nativeElement.querySelector(`[aria-label="Comment ${c.id}"]`);
      box?.scrollIntoView({ block: 'center' });
    }, { injector: this.injector });
  }

  private lineInDiff(c: CommentView): boolean {
    const p = this.patches()[c.path];
    if (!p || 'error' in p) return false;
    const want = c.end || c.start;
    return numberPatch(p.patch).some((l) => l.new === want && l.kind !== 'rem');
  }

  protected async setMode(m: Mode): Promise<void> {
    this.mode.set(m);
    if (m !== 'diff') await this.ensureContent();
  }

  protected setLayout(l: Layout): void { this.layout.set(l); remember('code-diff-layout', l); }

  /** Read the shown file's current content once, for the raw and rendered modes. */
  private async ensureContent(force = false): Promise<void> {
    const f = this.file();
    if (!f || (!force && this.contents()[f.path])) return;
    const path = f.path;
    let got: Content;
    try { got = await this.api.get<FileContentView>('universe/file', this.params({ file: path })); }
    catch (e) { got = { error: (e as Error).message }; }
    if (this.file()?.path === path) this.contents.update((c) => ({ ...c, [path]: got }));
  }

  /* ---- the editor --------------------------------------------------- */

  protected async toggleEdit(): Promise<void> {
    if (this.editing()) {
      if (!this.leaveDraft()) return;
      this.editing.set(false);
      return;
    }
    const f = this.file();
    if (!f) return;
    // What is edited is the file as it is now, read fresh: a copy from before
    // an agent's last write would be refused on save anyway.
    await this.ensureContent(true);
    const c = this.fileText();
    if (!c) return;
    if (c.truncated || c.bytes > EDIT_LIMIT) { this.toasts.show(`${f.path} is too large to edit here`, 'bad', 5000); return; }
    this.editing.set(true);
  }

  private startDraft(path: string, c: FileContentView): void {
    this.draftOf.set({ path, sha: c.sha256 ?? '', text: c.text });
    this.draft.set(c.text);
    this.conflict.set(null);
  }

  private dropDraft(): void {
    this.draftOf.set(null);
    this.draft.set(null);
    this.conflict.set(null);
  }

  /** Whether the draft may be left: nothing unsaved, or somebody said to drop it. */
  private leaveDraft(): boolean {
    if (this.dirty() && !confirm(`Discard the unsaved changes to ${this.draftOf()?.path}?`)) return false;
    this.dropDraft();
    return true;
  }

  protected discard(): void {
    const d = this.draftOf();
    if (d) this.draft.set(d.text);
    this.conflict.set(null);
  }

  /** Save the draft over the version it began from; with `over`, over the version that is there now. */
  protected async save(over = false): Promise<void> {
    const from = this.draftOf(), text = this.draft();
    if (!from || text === null || this.saving()) return;
    const sha = over ? this.conflict()?.sha256 ?? from.sha : from.sha;
    this.saving.set(true);
    try {
      const got = await this.api.post<FileContentView>('universe/file', {
        multiverse: this.multiverse(), universe: this.universe(), repo: this.repo(), file: from.path, text, sha256: sha,
      });
      this.contents.update((c) => ({ ...c, [from.path]: got }));
      this.draftOf.set({ path: from.path, sha: got.sha256 ?? '', text: got.text });
      this.draft.set(got.text);
      this.conflict.set(null);
      this.toasts.show(`Saved ${from.path}`, 'ok');
      // The diff and the counts are of what was there before: read them again.
      this.patches.update((p) => { const n = { ...p }; delete n[from.path]; return n; });
      void this.fetchPatch(from.path);
      void this.load();
      this.saved.emit();
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        this.conflict.set((e.body['current'] as FileContentView | undefined) ?? null);
      } else {
        this.toasts.show((e as Error).message, 'bad', 6000);
      }
    } finally {
      this.saving.set(false);
    }
  }

  /** Throw the draft away for the file as it now is on disk. */
  protected takeTheirs(): void {
    const c = this.conflict(), f = this.draftOf();
    if (!c || !f) return;
    this.contents.update((x) => ({ ...x, [f.path]: c }));
    this.startDraft(f.path, c);
  }

  protected toggleWrap(): void { this.wrap.update((w) => !w); remember('code-wrap', this.wrap() ? 'on' : 'off'); }
  protected pickRepo(repo: string): void { if (repo !== this.repo()) this.repoChange.emit(repo); }
  /** Lift the browser to fill the screen; the code tab's "Full view" calls this. */
  open(): void { this.expanded.set(true); }

  @HostListener('document:keydown', ['$event'])
  protected onKey(e: KeyboardEvent): void {
    if (e.key === 'Escape' && this.expanded()) { this.expanded.set(false); return; }
    // [ and ] step through the files, as long as nothing is being typed.
    const t = e.target as HTMLElement | null;
    if (e.ctrlKey || e.metaKey || e.altKey || (t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName)))) return;
    if (e.key === ']' || e.key === '[') {
      if (this.view() !== 'files' || !this.navigable()) return;
      e.preventDefault();
      this.step(e.key === ']' ? 1 : -1);
    }
  }

  protected fold(full: string): void {
    this.collapsed.update((o) => { const n = new Set(o); if (n.has(full)) n.delete(full); else n.add(full); return n; });
  }

  protected title(f: FileView): string { return f.oldPath ? `${f.oldPath} → ${f.path}` : f.path; }

  /* ---- the tree's width, dragged by its edge ------------------------- */

  // The width is kept in sixteenths of a rem (px at the default size), so the tree grows with the text.
  protected dragStart(e: PointerEvent): void {
    this.dragFrom = { x: e.clientX, w: this.treeWidth() };
    (e.target as HTMLElement).setPointerCapture(e.pointerId);
  }
  protected dragMove(e: PointerEvent): void {
    if (!this.dragFrom) return;
    this.treeWidth.set(Math.round(Math.min(560, Math.max(200, this.dragFrom.w + (e.clientX - this.dragFrom.x) * 16 / (parseFloat(getComputedStyle(document.documentElement).fontSize) || 16))) / 40) * 40);
  }
  protected dragEnd(): void {
    if (!this.dragFrom) return;
    this.dragFrom = null;
    remember('code-tree-width', String(this.treeWidth()));
  }
  protected widthKey(e: KeyboardEvent): void {
    const by = e.key === 'ArrowRight' ? 40 : e.key === 'ArrowLeft' ? -40 : 0;
    if (!by) return;
    e.preventDefault();
    this.treeWidth.set(Math.min(560, Math.max(200, this.treeWidth() + by)));
    remember('code-tree-width', String(this.treeWidth()));
  }
}

/** Hold or release the page scroll, so a scroll over the full-screen overlay stays in it. */
function lockScroll(on: boolean): void {
  try {
    document.documentElement.style.overflow = on ? 'hidden' : '';
  } catch { /* no document, e.g. server-side */ }
}
