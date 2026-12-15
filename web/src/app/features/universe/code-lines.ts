import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, computed, effect, inject, input, model, signal, untracked } from '@angular/core';
import { CommentView } from '../../core/models';
import { CommentPlace } from './code-comments';
import { CommentComposer, CommentThread } from './comment-thread';
import { LineKind } from './patch';

/** A numbered line, its code already coloured (html) or left as text (html null). */
export interface Line { kind: LineKind; old?: number; new?: number; mark: string; code: string; html: string | null }
export type Layout = 'unified' | 'split';

type Side = 'old' | 'new';
/** Which line of which text a line of the view is, for a comment on it. */
interface Anchor { side: Side; n: number }
interface Selection { side: Side; start: number; end: number; excerpt?: string }
/** Text selected in the code, offered as the subject of a comment. */
interface Offer { side: Side; start: number; end: number; text: string; x: number; y: number }
/** A row of the side-by-side view: the old line on the left, the new on the right, or one line across both. */
interface Pair { left?: Line; right?: Line; full?: Line; li: number; ri: number; fi: number }

/** The line a comment can be on: a removed line is in the old text, any other in the new. */
function anchorOf(l: Line | undefined): Anchor | null {
  if (!l) return null;
  if (l.kind === 'rem' && l.old) return { side: 'old', n: l.old };
  if ((l.kind === 'ins' || l.kind === 'ctx') && l.new) return { side: 'new', n: l.new };
  return null;
}
const keyOf = (a: Anchor) => `${a.side}:${a.n}`;
/** Where a comment's thread is drawn: under the last of its lines. */
const commentKey = (c: CommentView) => `${c.side === 'old' ? 'old' : 'new'}:${c.end || c.start}`;

/**
 * Lines of code with their numbers, read as a diff (one column or two side by
 * side) or as a file, and the comments on them drawn under the lines they are
 * about. A line number is the handle: a click picks the line and opens a box
 * for a comment, a shift-click stretches the pick to a range — on one side,
 * since a range across the old and new text is not a place in either file.
 *
 * Hovering a line shows a "+" in its number's place; pressing it and dragging
 * over more lines takes them all in, as a review does. Selecting text in the
 * code offers a comment on just that text. Selecting and copying work as ever.
 */
@Component({
  selector: 'mv-code-lines',
  imports: [CommentThread, CommentComposer],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './code-lines.html',
  styleUrl: './code-lines.css',
})
export class CodeLines {
  readonly lines = input.required<Line[]>();
  readonly layout = input<Layout>('unified');
  readonly wrap = input(true);
  readonly repo = input.required<string>();
  readonly path = input.required<string>();
  /** The comments on this file, open and resolved. */
  readonly comments = input<CommentView[]>([]);
  readonly canComment = input(true);
  /** Whether the box for a comment on the whole file is open: the file bar's button sets it. */
  readonly composeFile = model(false);


  protected readonly sel = signal<Selection | null>(null);
  /** The comment offered on text selected in the code, with where to show the button. */
  protected readonly offer = signal<Offer | null>(null);
  /** Where a drag over the line numbers began, while one is going on. */
  private drag: { side: Side; from: number; moved: boolean; was: Selection | null } | null = null;
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  /** Two number columns for a diff, one for a file. */
  protected readonly twoNumbers = computed(() => this.lines().some((l) => l.kind !== 'ctx' || l.old !== undefined));
  protected readonly split = computed(() => this.layout() === 'split' && this.twoNumbers());
  protected readonly anchors = computed(() => this.lines().map(anchorOf));
  /** The number columns are as wide as the largest number in them. */
  protected readonly numWidth = computed(() => {
    let most = 0;
    for (const l of this.lines()) most = Math.max(most, l.old ?? 0, l.new ?? 0);
    return `calc(${String(most).length}ch + 22px)`;
  });

  protected readonly pairs = computed<Pair[]>(() => {
    if (!this.split()) return [];
    const out: Pair[] = [];
    const ls = this.lines();
    let i = 0;
    while (i < ls.length) {
      const l = ls[i];
      if (l.kind === 'hunk' || l.kind === 'meta') { out.push({ full: l, li: -1, ri: -1, fi: i }); i++; continue; }
      if (l.kind === 'ctx') { out.push({ left: l, right: l, li: i, ri: i, fi: -1 }); i++; continue; }
      // A run of removals and the additions after it face each other, line for line.
      const rem: number[] = [], ins: number[] = [];
      while (i < ls.length && ls[i].kind === 'rem') rem.push(i++);
      while (i < ls.length && ls[i].kind === 'ins') ins.push(i++);
      for (let k = 0; k < Math.max(rem.length, ins.length); k++) {
        const a = rem[k] ?? -1, b = ins[k] ?? -1;
        out.push({ left: a >= 0 ? ls[a] : undefined, right: b >= 0 ? ls[b] : undefined, li: a, ri: b, fi: -1 });
      }
    }
    return out;
  });

  /** The threads, by the line they hang under. */
  private readonly byKey = computed(() => {
    const m = new Map<string, CommentView[]>();
    for (const c of this.comments()) {
      if (!c.start) continue;
      const k = commentKey(c);
      m.set(k, [...(m.get(k) ?? []), c]);
    }
    return m;
  });
  /** The lines that have a comment, for a mark in the gutter. */
  private readonly marked = computed(() => {
    const s = new Set<string>();
    for (const c of this.comments()) {
      if (!c.start) continue;
      const side = c.side === 'old' ? 'old' : 'new';
      for (let n = c.start; n <= (c.end || c.start); n++) s.add(`${side}:${n}`);
    }
    return s;
  });
  protected readonly fileComments = computed(() => this.comments().filter((c) => !c.start));
  /**
   * Comments on lines this view does not show: outside the diff's hunks, or on
   * old lines when the file is shown as it is now. They go at the top, with
   * the lines they were about quoted, rather than nowhere.
   */
  protected readonly elsewhere = computed(() => {
    const shown = new Set(this.anchors().filter((a): a is Anchor => !!a).map(keyOf));
    return this.comments().filter((c) => c.start && !shown.has(commentKey(c)));
  });

  constructor() {
    // Another file is another place: what was picked in the last one is not in this one.
    effect(() => { this.path(); this.repo(); untracked(() => { this.sel.set(null); this.offer.set(null); }); });
    const up = () => this.endDrag();
    const selection = () => { if (window.getSelection()?.isCollapsed) this.offer.set(null); };
    document.addEventListener('pointerup', up);
    document.addEventListener('selectionchange', selection);
    inject(DestroyRef).onDestroy(() => { document.removeEventListener('pointerup', up); document.removeEventListener('selectionchange', selection); });
  }

  /** The code of each line by its place, for the lines a thread is on. */
  private readonly codeAt = computed(() => {
    const m = new Map<string, string>();
    this.lines().forEach((l) => { const a = anchorOf(l); if (a) m.set(keyOf(a), l.code); });
    return m;
  });
  protected linesOf(c: CommentView): string[] | null {
    if (!c.start) return null;
    const side = c.side === 'old' ? 'old' : 'new', out: string[] = [];
    for (let n = c.start; n <= (c.end || c.start); n++) {
      const code = this.codeAt().get(`${side}:${n}`);
      if (code === undefined) return null;
      out.push(code);
    }
    return out;
  }

  protected threadsAt(i: number): CommentView[] {
    const a = this.anchors()[i];
    return a ? this.byKey().get(keyOf(a)) ?? [] : [];
  }
  protected composerAt(i: number): boolean {
    const a = this.anchors()[i], s = this.sel();
    return !!a && !!s && a.side === s.side && a.n === s.end;
  }
  protected selected(i: number): boolean {
    const a = this.anchors()[i], s = this.sel();
    return !!a && !!s && a.side === s.side && a.n >= s.start && a.n <= s.end;
  }
  protected hasComment(i: number): boolean {
    const a = this.anchors()[i];
    return !!a && this.marked().has(keyOf(a));
  }

  /** Where a pair of the side-by-side view hangs its threads and its box: after the side that has them. */
  protected pairIndexes(p: Pair): number[] {
    if (p.li >= 0 && p.li === p.ri) return [p.li];
    return [p.li, p.ri].filter((i) => i >= 0);
  }

  protected readonly place = computed<CommentPlace | null>(() => {
    const s = this.sel();
    if (!s) return null;
    const shown = this.lines().filter((l) => { const a = anchorOf(l); return a && a.side === s.side && a.n >= s.start && a.n <= s.end; });
    const where = { repo: this.repo(), path: this.path(), start: s.start, end: s.end, side: s.side };
    // A range over a gap between hunks has lines nobody saw: no quote from the
    // page then, and the server quotes the file, whole.
    if (shown.length !== s.end - s.start + 1) return where;
    const lines = shown.map((l) => l.code).join('\n');
    return { ...where, quote: s.excerpt || lines, lines };
  });
  protected readonly filePlace = computed<CommentPlace>(() => ({ repo: this.repo(), path: this.path() }));

  /**
   * Pressing a line's number (or the "+" over it) picks the line; dragging
   * over more numbers stretches the pick, on the same side; with shift it
   * stretches from the pick already made. Pressing the one line picked again
   * puts it down.
   */
  protected press(e: PointerEvent, i: number): void {
    if (!this.canComment() || e.button !== 0) return;
    const a = this.anchors()[i];
    if (!a) return;
    e.preventDefault();
    window.getSelection()?.removeAllRanges();
    this.offer.set(null);
    const s = this.sel();
    if (e.shiftKey && s && s.side === a.side) {
      this.sel.set({ side: a.side, start: Math.min(s.start, a.n), end: Math.max(s.end, a.n) });
      return;
    }
    this.drag = { side: a.side, from: a.n, moved: false, was: s };
    this.sel.set({ side: a.side, start: a.n, end: a.n });
  }

  /** While dragging, a line the pointer comes over joins the pick. */
  protected over(i: number): void {
    const d = this.drag, a = this.anchors()[i];
    if (!d || !a || a.side !== d.side) return;
    d.moved = d.moved || a.n !== d.from;
    this.sel.set({ side: d.side, start: Math.min(d.from, a.n), end: Math.max(d.from, a.n) });
  }

  private endDrag(): void {
    const d = this.drag;
    if (!d) return;
    this.drag = null;
    const w = d.was;
    // A press without a drag on the one line already picked: put it down.
    if (!d.moved && w && w.side === d.side && w.start === d.from && w.end === d.from && !w.excerpt) this.sel.set(null);
  }

  /** Text selected inside the code: offer a comment on it, by the end of the selection. */
  protected selected$(): void {
    if (!this.canComment() || this.drag) return;
    const s = window.getSelection();
    const text = s?.toString() ?? '';
    if (!s || s.isCollapsed || !text.trim() || s.rangeCount === 0) { this.offer.set(null); return; }
    const row = (n: Node | null) => (n instanceof Element ? n : n?.parentElement)?.closest<HTMLElement>('[data-i]');
    const a0 = row(s.anchorNode), b0 = row(s.focusNode);
    const root = this.host.nativeElement;
    if (!a0 || !b0 || !root.contains(a0) || !root.contains(b0)) { this.offer.set(null); return; }
    const a = this.anchors()[Number(a0.dataset['i'])], b = this.anchors()[Number(b0.dataset['i'])];
    if (!a || !b || a.side !== b.side) { this.offer.set(null); return; }
    const box = s.getRangeAt(0).getBoundingClientRect();
    const code = root.querySelector<HTMLElement>('.code')!;
    const at = code.getBoundingClientRect();
    this.offer.set({
      side: a.side, start: Math.min(a.n, b.n), end: Math.max(a.n, b.n), text: text.replace(/\n$/, ''),
      x: box.right - at.left + code.scrollLeft, y: box.bottom - at.top + code.scrollTop + 4,
    });
  }

  protected takeOffer(): void {
    const o = this.offer();
    if (!o) return;
    this.sel.set({ side: o.side, start: o.start, end: o.end, excerpt: o.text });
    this.offer.set(null);
    window.getSelection()?.removeAllRanges();
  }

  /** Which number of a line is its handle: the old one for a removed line, else the new. */
  protected hot(i: number, which: Side): boolean {
    const a = this.anchors()[i];
    return this.canComment() && !!a && a.side === which;
  }

  protected numTitle(i: number): string | null {
    return this.canComment() && this.anchors()[i] ? 'Comment on this line · drag, or shift-click, for a range' : null;
  }

  protected closeComposer(): void { this.sel.set(null); }
}
