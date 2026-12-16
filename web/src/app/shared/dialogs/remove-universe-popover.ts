import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, HostListener, effect, inject, input, signal, viewChild } from '@angular/core';
import { Ops } from '../../core/ops.service';
import { RemoveUniverseForm } from './remove-universe';
import { ErrorBox } from '../ui/error-box';
import { Icon } from '../ui/icon';

/**
 * The remove button beside Start and Stop, and the small widget that floats
 * under it asking for the universe's name. It is the same act as the dialog on
 * the Details tab — worktrees, containers and volumes go — so it asks the same:
 * the name typed, and a second, deliberate press for uncommitted work.
 */
@Component({
  selector: 'mv-remove-universe-popover',
  imports: [ErrorBox, Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <button #trigger type="button" class="btn danger" [disabled]="disabled()" [attr.title]="hint()" aria-haspopup="dialog" [attr.aria-expanded]="open()" (click)="toggle()">
      <mv-icon name="trash" /> Delete
    </button>
    @if (open()) {
      <form #pop class="pop" popover="manual" role="dialog" [style.top.px]="at().top" [style.left.px]="at().left" [attr.aria-label]="'Delete universe ' + universe()" (submit)="f.submit($event)">
        <p>Deletes its worktrees (uncommitted work is lost), containers, volumes and state. The shared clones are not touched.</p>
        <label>
          <span>Type <b class="mono">{{ universe() }}</b> to confirm</span>
          <input type="text" name="confirm" autocomplete="off" autocapitalize="off" spellcheck="false" #box
                 [placeholder]="universe()" [value]="f.typed()" (input)="f.typed.set($any($event.target).value)" />
        </label>
        @if (f.error()) { <mv-error [message]="f.error()!" /> }
        <div class="row">
          <button type="button" class="btn ghost small" (click)="open.set(false)">Cancel</button>
          <button type="submit" class="btn danger solid small" [disabled]="!f.ready() || f.busy()" [attr.aria-busy]="f.busy()">{{ f.force() ? 'Delete anyway' : 'Delete' }}</button>
        </div>
      </form>
    }`,
  styles: `
    :host { display: inline-block }
    /* In the top layer, so no panel that scrolls or clips (the side panel does both) cuts it off;
       placed by the button, kept inside the window. */
    .pop { position: fixed; inset: auto; margin: 0; width: min(21.25rem, calc(100vw - 2rem)); padding: .875rem; flex-direction: column; gap: .625rem; color: var(--text);
      background: var(--panel); border: 1px solid var(--bad); border-radius: var(--r-lg); box-shadow: 0 10px 30px rgb(0 0 0 / .28) }
    .pop:popover-open { display: flex }
    p { margin: 0; font-size: .86rem; color: var(--muted) }
    label { display: flex; flex-direction: column; gap: .3125rem; font-size: .86rem }
    input { padding: .4375rem .625rem; color: var(--text); font: inherit; background: var(--bg, var(--panel)); border: 1px solid var(--line); border-radius: var(--r-md) }
    input:focus-visible { outline: 2px solid var(--accent); outline-offset: 1px }
    .row { display: flex; justify-content: flex-end; gap: .5rem }
    /* Where the actions wrap, the button may sit at the left edge, so a box anchored to its right edge would leave the screen; a sheet at the bottom does not depend on where the header ends. */
    @media (max-width: 35em) { .pop { left: 1rem !important; right: 1rem; bottom: 1rem; top: auto !important; width: auto } }`,
})
export class RemoveUniversePopover {
  private readonly ops = inject(Ops);
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  readonly multiverse = input.required<string>();
  readonly universe = input.required<string>();
  readonly disabled = input(false);
  readonly hint = input<string | null>(null);

  protected readonly open = signal(false);
  protected readonly f = new RemoveUniverseForm(this.ops, () => this.multiverse(), () => this.universe(), () => this.open.set(false));

  private readonly box = viewChild<ElementRef<HTMLInputElement>>('box');
  private readonly trigger = viewChild.required<ElementRef<HTMLButtonElement>>('trigger');
  private readonly pop = viewChild<ElementRef<HTMLElement>>('pop');
  /** Where the box goes: under the button, or above it where there is no room below; inside the window. */
  protected readonly at = signal({ top: 0, left: 0 });

  constructor() {
    effect((onCleanup) => {
      const pop = this.pop()?.nativeElement;
      if (!pop) return;
      pop.showPopover();
      this.place(pop);
      // It grows when an error or the second press shows up: placed again, so it stays clear of its button and inside the window.
      const grown = new ResizeObserver(() => this.place(pop));
      grown.observe(pop);
      onCleanup(() => grown.disconnect());
      // `autofocus` does nothing on an element added after the page loaded, so the caret is put there by hand.
      this.box()?.nativeElement.focus();
    });
    // Any scrolling box that holds the button (the side panel scrolls on its own) moves it, and the box with it;
    // a scroll inside the box itself does not.
    const follow = (e: Event): void => { const p = this.pop()?.nativeElement; if (p && !p.contains(e.target as Node)) this.place(p); };
    document.addEventListener('scroll', follow, { capture: true, passive: true });
    inject(DestroyRef).onDestroy(() => document.removeEventListener('scroll', follow, { capture: true }));
  }

  private place(pop: HTMLElement): void {
    const b = this.trigger().nativeElement.getBoundingClientRect();
    const w = pop.offsetWidth, h = pop.offsetHeight, gap = 8, edge = 12;
    const left = Math.min(Math.max(edge, b.left), innerWidth - w - edge);
    const below = b.bottom + gap;
    const top = below + h <= innerHeight - edge ? below : Math.max(edge, b.top - gap - h);
    this.at.set({ top, left });
  }

  protected toggle(): void {
    this.open.update((o) => !o);
    this.f.reset();
  }

  @HostListener('window:resize') onResize(): void { const p = this.pop()?.nativeElement; if (p) this.place(p); }

  @HostListener('document:click', ['$event']) onDocClick(e: Event): void {
    if (this.open() && !this.host.nativeElement.contains(e.target as Node)) this.open.set(false);
  }
  @HostListener('document:keydown.escape') onEscape(): void { this.open.set(false); }
}
