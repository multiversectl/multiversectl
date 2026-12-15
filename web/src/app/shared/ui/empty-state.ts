import { ChangeDetectionStrategy, Component, input } from '@angular/core';

/** An empty screen is an invitation to act: say what is missing and what to do. */
@Component({
  selector: 'mv-empty',
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <div class="empty">
      <strong>{{ title() }}</strong>
      <p><ng-content /></p>
    </div>`,
  styles: `
    .empty { padding: 1.75rem 1.25rem; border: 1px dashed var(--line); border-radius: var(--r-lg); text-align: center; color: var(--muted) }
    strong { display: block; color: var(--text); margin-bottom: .25rem } p { margin: 0 }`,
})
export class EmptyState {
  readonly title = input.required<string>();
}
