import { ChangeDetectionStrategy, Component, ElementRef, computed, inject, input, model, output, afterNextRender } from '@angular/core';

/**
 * A plain editor for one file: the text in a textarea, its line numbers beside
 * it. Nothing clever — no completion, no colours — because the real editing is
 * done in an editor or by an agent, and this is for the fix that is quicker to
 * make than to describe. Tab indents rather than leaving the box, and
 * Ctrl/Cmd+S saves, which is what fingers do anyway.
 *
 * The box is as tall as the text and never wraps, so the page scrolls it like
 * the code views and the numbers beside it always line up with its lines.
 */
@Component({
  selector: 'mv-code-editor',
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <div class="ed">
      <pre class="nums" aria-hidden="true">{{ numbers() }}</pre>
      <textarea #area [value]="value()" (input)="value.set(area.value)" (keydown)="keys($event, area)"
                [attr.rows]="rows()" spellcheck="false" autocapitalize="off" autocomplete="off"
                wrap="off" [attr.aria-label]="'Edit ' + path()"></textarea>
    </div>`,
  styles: `
    :host { display: block }
    .ed { display: grid; grid-template-columns: auto minmax(0, 1fr); background: var(--sunk); font: var(--code-size, .875rem)/var(--code-line, 1.375rem) var(--mono); overflow-x: auto }
    .nums { margin: 0; padding: .5rem .5rem .5rem .375rem; text-align: right; color: var(--faint); font: inherit; font-size: .88em; user-select: none; border-right: 1px solid var(--line-soft); min-width: 3ch }
    textarea { display: block; width: 100%; box-sizing: border-box; margin: 0; padding: .5rem .75rem; border: 0; outline: none; resize: none; overflow: hidden;
      background: var(--sunk); color: var(--text); font: inherit; tab-size: 4; white-space: pre; caret-color: var(--accent) }
    textarea:focus { box-shadow: inset 0 0 0 2px var(--accent) }`,
})
export class CodeEditor {
  readonly value = model.required<string>();
  readonly path = input('');
  readonly save = output<void>();

  protected readonly lineCount = computed(() => this.value().split('\n').length);
  protected readonly rows = computed(() => this.lineCount() + 1);
  protected readonly numbers = computed(() => Array.from({ length: this.lineCount() }, (_, i) => i + 1).join('\n'));

  constructor() {
    const host = inject<ElementRef<HTMLElement>>(ElementRef);
    afterNextRender(() => host.nativeElement.querySelector('textarea')?.focus({ preventScroll: true }));
  }

  protected keys(e: KeyboardEvent, area: HTMLTextAreaElement): void {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
      e.preventDefault();
      this.save.emit();
      return;
    }
    if (e.key === 'Tab' && !e.ctrlKey && !e.metaKey && !e.altKey) {
      e.preventDefault();
      // insertText keeps the browser's undo; setRangeText is the fallback where it is gone.
      if (!document.execCommand?.('insertText', false, '\t')) {
        area.setRangeText('\t', area.selectionStart, area.selectionEnd, 'end');
        this.value.set(area.value);
      }
    }
  }
}
