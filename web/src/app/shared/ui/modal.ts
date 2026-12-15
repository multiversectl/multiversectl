import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, afterNextRender, inject, input, output, viewChild } from '@angular/core';


const LIGHT_DISMISS = typeof HTMLDialogElement !== 'undefined' && 'closedBy' in HTMLDialogElement.prototype;
/**
 * A dialog on the platform's own <dialog>: focus is trapped, Escape closes it,
 * and what is behind it is inert. The parent shows it by rendering it and hides
 * it by removing it when `closed` fires.
 */
@Component({
  selector: 'mv-modal',
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <dialog #dlg class="modal" closedby="any" [attr.aria-label]="title()" (close)="closed.emit()" (click)="backdrop($event)">
      <div class="modal-body">
        <h2>{{ title() }}</h2>
        <ng-content />
      </div>
    </dialog>`,
  styles: `
    dialog { border: 1px solid var(--line); border-radius: var(--r-lg); background: var(--panel); color: var(--text); padding: 0;
      width: min(33.75rem, calc(100vw - 2rem)); max-height: calc(100dvh - 3rem); animation: pop .16s ease-out }
    @keyframes pop { from { transform: translateY(.375rem) scale(.98); opacity: 0 } }
    @media (prefers-reduced-motion: reduce) { dialog { animation: none } }
    dialog::backdrop { background: rgb(8 12 16 / .6); overflow: hidden; overscroll-behavior: contain }
    dialog:modal { overscroll-behavior: contain }
    .modal-body { padding: 1.375rem 1.5rem 1.25rem } h2 { margin: 0 0 .875rem; font-size: 1.15rem; letter-spacing: -.01em }`,
})
export class Modal {
  readonly title = input.required<string>();
  readonly closed = output<void>();
  private readonly dlg = viewChild.required<ElementRef<HTMLDialogElement>>('dlg');

  constructor() {
    // The dialog is removed rather than closed, so focus is put back by hand: on
    // what had it when the dialog opened.
    const opener = document.activeElement as HTMLElement | null;
    inject(DestroyRef).onDestroy(() => { if (opener?.isConnected) opener.focus(); });
    afterNextRender(() => this.dlg().nativeElement.showModal());
  }

  close(): void { this.dlg().nativeElement.close(); }
    protected backdrop(e: MouseEvent): void {
    // closedby="any" does this where it is supported; elsewhere a press whose target is the dialog itself fell outside its content.
    if (!LIGHT_DISMISS && e.target === this.dlg().nativeElement) this.close();
  }
}
