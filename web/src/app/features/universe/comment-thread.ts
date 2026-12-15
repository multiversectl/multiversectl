import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, Injector, afterNextRender, computed, inject, input, output, signal } from '@angular/core';
import { CommentView } from '../../core/models';
import { Events } from '../../core/events.service';
import { Toasts } from '../../core/toast.service';
import { AgoPipe } from '../../shared/ui/ago.pipe';
import { Icon } from '../../shared/ui/icon';
import { CodeComments, CommentPlace, partsOf } from './code-comments';

/** Where a comment points, the way the command line writes it: path:12-18. */
export function whereOf(c: { path: string; start?: number; end?: number; side?: string }): string {
  if (!c.path) return 'the universe';
  const lines = c.start ? (c.end && c.end > c.start ? `:${c.start}-${c.end}` : `:${c.start}`) : '';
  return c.path + lines + (c.side === 'old' ? ' (before the change)' : '');
}

const CSS = `
  :host { display: block; font-family: var(--sans) }
  .box { margin: .375rem .625rem .5rem; border: 1px solid var(--line); border-radius: var(--r-md); background: var(--panel); overflow: hidden; white-space: normal; text-indent: 0 }
  .box.resolved { background: var(--sunk) }
  .head { display: flex; align-items: center; gap: .5rem; padding: .375rem .625rem; font-size: .8rem; color: var(--muted); border-bottom: 1px solid var(--line-soft) }
  .box.folded .head { border-bottom: 0 }
  .head button.fold { all: unset; display: inline-flex; align-items: center; gap: .375rem; cursor: pointer; flex: 1; min-width: 0 }
  .head .who { color: var(--text); font-weight: 600 }
  .head .where { font-family: var(--mono); overflow: hidden; text-overflow: ellipsis; white-space: nowrap }
  .head .gist { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--muted) }
  .tag { font-size: .72rem; font-weight: 600; padding: 1px .4375rem; border-radius: 99px; background: var(--ok-bg); color: var(--ok); flex: none }
  .tag.open { background: var(--warn-bg); color: var(--warn) }
  .quote { margin: 0; padding: .375rem .625rem; font: .76rem/1.45 var(--mono); color: var(--muted); background: var(--sunk); white-space: pre-wrap; overflow-wrap: anywhere; border-bottom: 1px solid var(--line-soft); max-height: 9rem; overflow: auto }
  .msg { padding: .5rem .625rem; font-size: .88rem; line-height: 1.5; white-space: pre-wrap; overflow-wrap: anywhere; color: var(--text) }
  .reply { border-top: 1px solid var(--line-soft); padding: .4375rem .625rem .5rem 1.375rem }
  .reply .by { font-size: .78rem; color: var(--muted); margin-bottom: .125rem } .reply .by b { color: var(--text) }
  .reply .t { font-size: .86rem; line-height: 1.5; white-space: pre-wrap; overflow-wrap: anywhere }
  .foot { display: flex; align-items: center; gap: .375rem; padding: .4375rem .625rem; border-top: 1px solid var(--line-soft); flex-wrap: wrap }
  .foot .grow { flex: 1 }
  /* The box grows with what is written, up to a point, where it scrolls. */
  textarea { width: 100%; field-sizing: content; min-block-size: 3lh; max-block-size: 16lh; resize: vertical; font: .86rem/1.45 var(--sans); padding: .375rem .5rem; border: 1px solid var(--line); border-radius: var(--r-sm); background: var(--bg); color: var(--text); box-sizing: border-box }
  textarea:focus { outline: 2px solid var(--accent); outline-offset: -1px }
  .write { padding: .5rem .625rem; border-top: 1px solid var(--line-soft); display: flex; flex-direction: column; gap: .375rem }
  .write .row { display: flex; gap: .375rem; justify-content: flex-end; align-items: center; flex-wrap: wrap }
  .hint { font-size: .74rem; color: var(--faint); margin-right: auto }
  .danger { color: var(--bad) }
  /* A suggested change: the lines it replaces over the lines it proposes, as a review shows it. */
  .sugg { margin: .25rem .625rem .5rem; border: 1px solid var(--line); border-radius: var(--r-sm); overflow: hidden }
  .sugg .sh { display: flex; align-items: center; gap: .5rem; padding: .25rem .5rem; font-size: .78rem; color: var(--muted); background: var(--sunk); border-bottom: 1px solid var(--line-soft) }
  .sugg .sh .grow { flex: 1 }
  .sugg pre { margin: 0; padding: .125rem 0; font: var(--code-size, .875rem)/var(--code-line, 1.4rem) var(--mono); overflow-x: auto }
  .sugg .l { display: block; padding: 0 .625rem; white-space: pre }
  .sugg .l::before { display: inline-block; width: 1.4em; color: var(--muted) }
  .sugg .l.rem { background: var(--bad-bg) } .sugg .l.rem::before { content: '-'; color: var(--bad) }
  .sugg .l.ins { background: var(--ok-bg) } .sugg .l.ins::before { content: '+'; color: var(--ok) }
  .what { display: flex; align-items: baseline; gap: .375rem; flex-wrap: wrap; padding: .375rem .625rem 0; font-size: .8rem; color: var(--muted) }
  .what b { color: var(--text); font-weight: 600 }
  .what code { padding: 0 .3125rem; border-radius: .25rem; background: var(--accent-soft); color: var(--text); white-space: pre-wrap; overflow-wrap: anywhere; max-width: 60ch }
`;

/**
 * One comment and its replies. The page writes as "user"; an agent answers
 * from a shell with `universe comments reply`, and its replies show up here
 * on the next read. A resolved comment is folded to one line, so the open
 * ones are what the eye lands on.
 */
@Component({
  selector: 'mv-comment-thread',
  imports: [AgoPipe, Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @let c = comment();
    <div class="box" [class.resolved]="c.resolved" [class.folded]="folded()" role="group" [attr.aria-label]="'Comment ' + c.id">
      <div class="head">
        <button type="button" class="fold" (click)="open.set(!open())" [attr.aria-expanded]="!folded()" [title]="folded() ? 'Show the comment' : 'Fold the comment'">
          <mv-icon [name]="folded() ? 'chevron' : 'chevronDown'" />
          <span class="who">{{ c.by || 'someone' }}</span>
          @if (showWhere()) { <span class="where">{{ where() }}</span> }
          <span>{{ c.at | ago }}</span>
          @if (folded()) { <span class="gist">{{ gist() }}</span> }
        </button>
        @if (c.replies.length) { <span title="Replies"><mv-icon name="comment" /> {{ c.replies.length }}</span> }
        <span class="tag" [class.open]="!c.resolved">{{ c.resolved ? 'resolved' : 'open' }}</span>
      </div>
      @if (!folded()) {
        @if (showQuote() && c.quote) { <pre class="quote">{{ c.quote }}</pre> }
        @if (before(); as b) { <div class="what">The lines then:</div><pre class="quote">{{ b }}</pre> }
        @if (excerpt(); as x) { <div class="what">on <code [title]="x">{{ x.length > 80 ? x.slice(0, 80) + '…' : x }}</code></div> }
        @for (p of parts(); track $index) {
          @if (p.kind === 'text') { <div class="msg">{{ p.text }}</div> }
          @else {
            <div class="sugg" role="group" aria-label="Suggested change">
              <div class="sh">
                <mv-icon name="edit" /> Suggested change<span class="grow"></span>
                @if (canApply()) {
                  <button type="button" class="btn small" [disabled]="busy()" (click)="apply(p.code)" title="Write these lines over the ones commented on, then resolve the comment">Apply</button>
                }
              </div>
              <pre>@for (l of replaced(); track $index) {<span class="l rem">{{ l }}</span>}@for (l of p.code.split('\n'); track $index) {<span class="l ins">{{ l }}</span>}</pre>
            </div>
          }
        }
        @for (r of c.replies; track $index) {
          <div class="reply"><div class="by"><b>{{ r.by || 'someone' }}</b> · {{ r.at | ago }}</div><div class="t">{{ r.text }}</div></div>
        }
        @if (!readOnly()) {
          @if (replying()) {
            <div class="write">
              <textarea #box aria-label="Reply" placeholder="Reply…" (keydown)="keys($event, box)"></textarea>
              <div class="row">
                <span class="hint">Ctrl+Enter to send</span>
                <button type="button" class="btn small ghost" (click)="replying.set(false)">Cancel</button>
                @if (!c.resolved) { <button type="button" class="btn small" [disabled]="busy()" (click)="send(box, true)">Reply and resolve</button> }
                <button type="button" class="btn small primary" [disabled]="busy()" (click)="send(box, false)">Reply</button>
              </div>
            </div>
          } @else {
            <div class="foot">
              <button type="button" class="btn small ghost" (click)="startReply()"><mv-icon name="comment" /> Reply</button>
              @if (c.resolved) {
                <button type="button" class="btn small ghost" [disabled]="busy()" (click)="act('reopen')">Reopen</button>
              } @else {
                <button type="button" class="btn small ghost" [disabled]="busy()" (click)="act('resolve')"><mv-icon name="check" /> Resolve</button>
              }
              @if (jumpable()) { <button type="button" class="btn small ghost" (click)="jump.emit()">Show in file</button> }
              <span class="grow"></span>
              <button type="button" class="btn small ghost" [class.danger]="removing()" [disabled]="busy()" (click)="remove()" [title]="removing() ? 'Click again to delete' : 'Delete the comment'" [attr.aria-label]="removing() ? 'Delete the comment: click again to confirm' : 'Delete the comment'">
                <mv-icon name="trash" /> {{ removing() ? 'Delete?' : '' }}
              </button>
            </div>
          }
        }
      }
    </div>`,
  styles: CSS,
})
export class CommentThread {
  readonly comment = input.required<CommentView>();
  /** Say which file and lines it is on: where it is shown away from them. */
  readonly showWhere = input(false);
  /** Show the lines it was made on: where they are not on screen beside it. */
  readonly showQuote = input(false);
  /** The lines it is on as the view shows them, where it is drawn under them. */
  readonly lines = input<string[] | null>(null);
  /** Offer to go to the place in the file, from a list of comments. */
  readonly jumpable = input(false);
  readonly jump = output<void>();

  private readonly comments = inject(CodeComments);
  private readonly toasts = inject(Toasts);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly injector = inject(Injector);
  protected readonly readOnly = inject(Events).readOnly;

  /** Whether it was opened or folded by hand; unset, a resolved one is folded. */
  protected readonly open = signal<boolean | null>(null);
  protected readonly folded = computed(() => !(this.open() ?? !this.comment().resolved));
  protected readonly replying = signal(false);
  protected readonly busy = signal(false);
  protected readonly removing = signal(false);
  protected readonly where = computed(() => whereOf(this.comment()));
  protected readonly parts = computed(() => partsOf(this.comment().text));
  /** The lines a suggestion replaces: the quote, when it is the whole of them. */
  protected readonly replaced = computed(() => {
    const c = this.comment(), shown = this.lines();
    if (shown?.length) return shown;
    const n = c.start ? (c.end || c.start) - c.start + 1 : 0;
    const q = c.quote?.split('\n') ?? [];
    return n && q.length === n ? q : [];
  });
  /** The part of its lines it is about, when it is only a part of them. */
  protected readonly excerpt = computed(() => {
    const c = this.comment(), shown = this.lines();
    const now = shown?.join('\n') ?? '';
    return now && c.quote && c.quote !== now && now.includes(c.quote) ? c.quote : '';
  });
  /** The lines changed since the comment: what they were then, to read it by. */
  protected readonly before = computed(() => {
    const c = this.comment(), shown = this.lines();
    return shown?.length && c.quote && !shown.join('\n').includes(c.quote) ? c.quote : '';
  });
  /** The one line a folded comment shows: what it says, a suggestion named as such. */
  protected readonly gist = computed(() => {
    const p = this.parts();
    const t = p.find((x) => x.kind === 'text');
    return t && t.kind === 'text' && t.text ? t.text : p.some((x) => x.kind === 'suggestion') ? 'Suggested change' : this.comment().text;
  });
  protected readonly canApply = computed(() => {
    const c = this.comment();
    return !this.readOnly() && !c.resolved && !!c.start && c.side !== 'old';
  });
  private timer: ReturnType<typeof setTimeout> | undefined;

  constructor() { inject(DestroyRef).onDestroy(() => clearTimeout(this.timer)); }

  protected startReply(): void {
    this.replying.set(true);
    afterNextRender(() => this.host.nativeElement.querySelector('textarea')?.focus({ preventScroll: true }), { injector: this.injector });
  }

  protected keys(e: KeyboardEvent, box: HTMLTextAreaElement): void {
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); void this.send(box, false); }
    if (e.key === 'Escape') { e.stopPropagation(); this.replying.set(false); }
  }

  protected async send(box: HTMLTextAreaElement, resolve: boolean): Promise<void> {
    const text = box.value.trim();
    if (!text) { box.focus(); return; }
    await this.run(async () => {
      await this.comments.reply(this.comment().id, text);
      if (resolve) await this.comments.resolve(this.comment().id);
      this.replying.set(false);
    });
  }

  protected act(what: 'resolve' | 'reopen'): Promise<void> {
    return this.run(() => (what === 'resolve' ? this.comments.resolve(this.comment().id) : this.comments.reopen(this.comment().id)));
  }

  protected apply(code: string): Promise<void> {
    return this.run(async () => {
      await this.comments.apply(this.comment(), code);
      this.toasts.show(`Applied to ${this.comment().path}`, 'ok');
    });
  }

  /** First click asks, second deletes, and the question goes away on its own. */
  protected async remove(): Promise<void> {
    if (!this.removing()) {
      this.removing.set(true);
      clearTimeout(this.timer);
      this.timer = setTimeout(() => this.removing.set(false), 4000);
      return;
    }
    await this.run(() => this.comments.remove(this.comment().id));
  }

  private async run(fn: () => Promise<void>): Promise<void> {
    this.busy.set(true);
    try { await fn(); } catch (e) { this.toasts.show((e as Error).message, 'bad', 6000); } finally { this.busy.set(false); }
  }
}

/** The box a new comment is written in, under the lines it is about or atop the file. */
@Component({
  selector: 'mv-comment-composer',
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <div class="box">
      <div class="what">
        <b>{{ label() }}</b>@if (place().side === 'old') { <span>(before the change)</span> }
        @if (excerpt(); as x) { <span>on</span> <code [title]="x">{{ x.length > 80 ? x.slice(0, 80) + '…' : x }}</code> }
      </div>
      <div class="write">
        <textarea #box [attr.aria-label]="label()" [placeholder]="label() + ' — for whoever works in this universe'" (keydown)="keys($event, box)"></textarea>
        <div class="row">
          <span class="hint">Ctrl+Enter to comment · Esc to cancel</span>
          @if (canSuggest()) {
            <button type="button" class="btn small ghost" (click)="suggest(box)" title="Propose new text for these lines, which can be applied with one click"><mv-icon name="edit" /> Suggest change</button>
          }
          <button type="button" class="btn small ghost" (click)="closed.emit()">Cancel</button>
          <button type="button" class="btn small primary" [disabled]="busy()" (click)="send(box)">Comment</button>
        </div>
      </div>
    </div>`,
  imports: [Icon],
  styles: CSS + `.write { border-top: 0 }`,
})
export class CommentComposer {
  readonly place = input.required<CommentPlace>();
  readonly closed = output<void>();

  private readonly comments = inject(CodeComments);
  private readonly toasts = inject(Toasts);
  protected readonly busy = signal(false);
  protected readonly label = computed(() => {
    const p = this.place();
    if (!p.path) return 'Comment for the universe';
    return p.start ? `Comment on ${p.end && p.end > p.start ? `lines ${p.start}–${p.end}` : `line ${p.start}`}` : `Comment on ${p.path}`;
  });
  /** The part of the lines that was selected, when it was only a part. */
  protected readonly excerpt = computed(() => {
    const p = this.place();
    return p.lines !== undefined && p.quote && p.quote !== p.lines ? p.quote : '';
  });
  protected readonly canSuggest = computed(() => !!this.place().start && this.place().side !== 'old');

  /** Puts the lines in a suggestion block, ready to be rewritten, and selects them. */
  protected suggest(box: HTMLTextAreaElement): void {
    const p = this.place();
    const code = p.lines ?? p.quote ?? '';
    const head = '```suggestion\n';
    const at = box.selectionStart ?? box.value.length;
    const before = box.value.slice(0, at), after = box.value.slice(at);
    const lead = before && !before.endsWith('\n') ? '\n' : '';
    box.value = before + lead + head + code + '\n```\n' + after;
    const from = before.length + lead.length + head.length;
    box.focus();
    box.setSelectionRange(from, from + code.length);
  }

  constructor() {
    const host = inject<ElementRef<HTMLElement>>(ElementRef);
    // The box opens under the line just clicked: in sight already, so focusing it must not move the page.
    afterNextRender(() => host.nativeElement.querySelector('textarea')?.focus({ preventScroll: true }));
  }

  protected keys(e: KeyboardEvent, box: HTMLTextAreaElement): void {
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); void this.send(box); }
    if (e.key === 'Escape') { e.stopPropagation(); this.closed.emit(); }
  }

  protected async send(box: HTMLTextAreaElement): Promise<void> {
    const text = box.value.trim();
    if (!text) { box.focus(); return; }
    this.busy.set(true);
    try {
      await this.comments.add(this.place(), text);
      this.closed.emit();
    } catch (e) {
      this.toasts.show((e as Error).message, 'bad', 6000);
    } finally {
      this.busy.set(false);
    }
  }
}
