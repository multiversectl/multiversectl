import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, Injector, afterNextRender, computed, inject, input, output, signal } from '@angular/core';
import { CommentView } from '../../core/models';
import { Events } from '../../core/events.service';
import { Toasts } from '../../core/toast.service';
import { AgoPipe } from '../../shared/ui/ago.pipe';
import { Icon } from '../../shared/ui/icon';
import { CodeComments, CommentPlace } from './code-comments';

/** Where a comment points, the way the command line writes it: path:12-18. */
export function whereOf(c: { path: string; start?: number; end?: number; side?: string }): string {
  const lines = c.start ? (c.end && c.end > c.start ? `:${c.start}-${c.end}` : `:${c.start}`) : '';
  return c.path + lines + (c.side === 'old' ? ' (before the change)' : '');
}

const CSS = `
  :host { display: block; font-family: var(--sans) }
  .box { margin: 6px 10px 8px; border: 1px solid var(--line); border-radius: var(--r-md); background: var(--panel); overflow: hidden; white-space: normal; text-indent: 0 }
  .box.resolved { background: var(--sunk) }
  .head { display: flex; align-items: center; gap: 8px; padding: 6px 10px; font-size: .8rem; color: var(--muted); border-bottom: 1px solid var(--line-soft) }
  .box.folded .head { border-bottom: 0 }
  .head button.fold { all: unset; display: inline-flex; align-items: center; gap: 6px; cursor: pointer; flex: 1; min-width: 0 }
  .head .who { color: var(--text); font-weight: 600 }
  .head .where { font-family: var(--mono); overflow: hidden; text-overflow: ellipsis; white-space: nowrap }
  .head .gist { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--muted) }
  .tag { font-size: .72rem; font-weight: 600; padding: 1px 7px; border-radius: 99px; background: var(--ok-bg); color: var(--ok); flex: none }
  .tag.open { background: var(--warn-bg); color: var(--warn) }
  .quote { margin: 0; padding: 6px 10px; font: .76rem/1.45 var(--mono); color: var(--muted); background: var(--sunk); white-space: pre-wrap; overflow-wrap: anywhere; border-bottom: 1px solid var(--line-soft); max-height: 9rem; overflow: auto }
  .msg { padding: 8px 10px; font-size: .88rem; line-height: 1.5; white-space: pre-wrap; overflow-wrap: anywhere; color: var(--text) }
  .reply { border-top: 1px solid var(--line-soft); padding: 7px 10px 8px 22px }
  .reply .by { font-size: .78rem; color: var(--muted); margin-bottom: 2px } .reply .by b { color: var(--text) }
  .reply .t { font-size: .86rem; line-height: 1.5; white-space: pre-wrap; overflow-wrap: anywhere }
  .foot { display: flex; align-items: center; gap: 6px; padding: 7px 10px; border-top: 1px solid var(--line-soft); flex-wrap: wrap }
  .foot .grow { flex: 1 }
  /* The box grows with what is written, up to a point, where it scrolls. */
  textarea { width: 100%; field-sizing: content; min-block-size: 3lh; max-block-size: 16lh; resize: vertical; font: .86rem/1.45 var(--sans); padding: 6px 8px; border: 1px solid var(--line); border-radius: var(--r-sm); background: var(--bg); color: var(--text); box-sizing: border-box }
  textarea:focus { outline: 2px solid var(--accent); outline-offset: -1px }
  .write { padding: 8px 10px; border-top: 1px solid var(--line-soft); display: flex; flex-direction: column; gap: 6px }
  .write .row { display: flex; gap: 6px; justify-content: flex-end; align-items: center; flex-wrap: wrap }
  .hint { font-size: .74rem; color: var(--faint); margin-right: auto }
  .danger { color: var(--bad) }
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
          @if (folded()) { <span class="gist">{{ c.text }}</span> }
        </button>
        @if (c.replies.length) { <span title="Replies"><mv-icon name="comment" /> {{ c.replies.length }}</span> }
        <span class="tag" [class.open]="!c.resolved">{{ c.resolved ? 'resolved' : 'open' }}</span>
      </div>
      @if (!folded()) {
        @if (showQuote() && c.quote) { <pre class="quote">{{ c.quote }}</pre> }
        <div class="msg">{{ c.text }}</div>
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
      <div class="write">
        <textarea #box [attr.aria-label]="label()" [placeholder]="label() + ' — for whoever works in this universe'" (keydown)="keys($event, box)"></textarea>
        <div class="row">
          <span class="hint">Ctrl+Enter to comment · Esc to cancel</span>
          <button type="button" class="btn small ghost" (click)="closed.emit()">Cancel</button>
          <button type="button" class="btn small primary" [disabled]="busy()" (click)="send(box)">Comment</button>
        </div>
      </div>
    </div>`,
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
    return p.start ? `Comment on ${p.end && p.end > p.start ? `lines ${p.start}–${p.end}` : `line ${p.start}`}` : `Comment on ${p.path}`;
  });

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
