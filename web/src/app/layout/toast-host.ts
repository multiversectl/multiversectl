import { ChangeDetectionStrategy, Component, ElementRef, effect, inject, untracked, viewChild } from '@angular/core';
import { Toasts } from '../core/toast.service';

type Announcer = Document & { ariaNotify?: (text: string) => void };

/**
 * The page's short messages, in the top layer as a manual popover: a modal
 * <dialog> is in the top layer too, and anything below it (however high its
 * z-index) is hidden behind its backdrop. Each new message shows the popover
 * again, which puts it above whatever dialog opened since. Where popovers are
 * missing it is still a fixed box in the corner.
 */
@Component({
  selector: 'mv-toast-host',
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <div #box class="toasts" popover="manual" role="region" aria-label="Notifications">
      <div [attr.aria-live]="notify ? null : 'polite'">
        @for (t of toasts.list(); track t.id) {
          <button type="button" class="toast" [class]="t.kind" (click)="toasts.dismiss(t.id)" title="Dismiss">{{ t.text }}</button>
        }
      </div>
    </div>`,
  styles: `
    .toasts { position: fixed; inset: auto 1rem 4.5rem auto; margin: 0; padding: 0; border: 0; background: none; overflow: visible; z-index: 40;
      max-width: min(26.25rem, calc(100vw - 2rem)) }
    .toasts > div { display: flex; flex-direction: column; gap: .5rem; align-items: flex-end }
    .toast { font: 500 var(--fs-sm) var(--sans); text-align: left; color: var(--text); background: var(--raise); border: 1px solid var(--line); border-left-width: 3px; border-radius: var(--r-md);
      padding: .625rem .875rem; box-shadow: 0 6px 24px rgb(0 0 0 / .18); cursor: pointer; animation: rise .16s ease-out }
    .toast.ok { border-left-color: var(--ok) } .toast.bad { border-left-color: var(--bad) } .toast.info { border-left-color: var(--info) }
    @keyframes rise { from { transform: translateY(.5rem); opacity: 0 } }
    @media (prefers-reduced-motion: reduce) { .toast { animation: none } }`,
})
export class ToastHost {
  protected readonly toasts = inject(Toasts);
  private readonly box = viewChild.required<ElementRef<HTMLElement>>('box');
  /** ariaNotify reaches a screen reader even while a modal makes the rest of the page inert; a live region there would not. */
  protected readonly notify = typeof (document as Announcer).ariaNotify === 'function';
  private lastId = 0;

  constructor() {
    effect(() => {
      const list = this.toasts.list();
      const el = this.box().nativeElement;
      const newest = list.at(-1);
      untracked(() => {
        if (!el.showPopover) return;
        const open = el.matches(':popover-open');
        if (!list.length) { if (open) el.hidePopover(); return; }
        if (newest && newest.id !== this.lastId) {
          // Shown again, it goes to the top of the top layer, over a dialog opened after it.
          if (open) el.hidePopover();
          el.showPopover();
          if (this.notify) (document as Announcer).ariaNotify!(newest.text);
        }
      });
      this.lastId = newest?.id ?? this.lastId;
    });
  }
}
