import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';

/**
 * A coding agent's mark: its tool's initial in a ring of the tool's colour
 * (Claude Code warm, Codex blue, others the accent), wherever an agent is named.
 */
@Component({
  selector: 'mv-agent-avatar',
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `{{ initial() }}`,
  host: { 'aria-hidden': 'true', '[attr.data-tool]': 'tool()' },
  styles: `
    :host { flex: none; display: inline-grid; place-items: center; inline-size: 1.4rem; block-size: 1.4rem; border-radius: 50%;
      font: 600 .7rem/1 var(--sans); text-transform: uppercase; --tone: var(--accent); color: var(--tone);
      background: color-mix(in oklab, var(--tone) 18%, transparent); box-shadow: inset 0 0 0 1px color-mix(in oklab, var(--tone) 45%, transparent) }
    :host([data-tool='claude']) { --tone: var(--warn) }
    :host([data-tool='codex']) { --tone: var(--info) }`,
})
export class AgentAvatar {
  readonly tool = input<string | undefined>('');
  protected readonly initial = computed(() => (this.tool() || 'a').charAt(0));
}
