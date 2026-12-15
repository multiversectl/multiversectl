import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { Api } from '../../core/api.service';
import { Events } from '../../core/events.service';
import { CODE_SIZES, Prefs, UI_SCALE } from '../../core/prefs.service';
import { SettingsView } from '../../core/models';
import { Toasts } from '../../core/toast.service';
import { CopyButton } from '../../shared/ui/copy-button';
import { ErrorBox } from '../../shared/ui/error-box';
import { Icon } from '../../shared/ui/icon';

/** The hook that has Claude Code pick up the comments left for it whenever it stops. */
export const CLAUDE_HOOK = `{
  "hooks": {
    "Stop": [
      { "hooks": [ { "type": "command", "command": "multiversectl universe comments waiting --hook claude" } ] }
    ]
  }
}`;

/** How this person reads (kept in the browser) and how the machine reaches its agents (kept in its config). */
@Component({
  selector: 'mv-settings-page',
  imports: [Icon, ErrorBox, CopyButton],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './settings-page.html',
  styleUrl: './settings-page.css',
})
export class SettingsPage {
  protected readonly prefs = inject(Prefs);
  protected readonly events = inject(Events);
  private readonly api = inject(Api);
  private readonly toasts = inject(Toasts);

  protected readonly sizes = CODE_SIZES;
  protected readonly scale = UI_SCALE;
  protected readonly hook = CLAUDE_HOOK;

  protected readonly settings = signal<SettingsView | null>(null);
  protected readonly error = signal('');
  protected readonly saving = signal(false);

  constructor() { void this.load(); }

  protected async load(): Promise<void> {
    try {
      this.settings.set(await this.api.get<SettingsView>('settings'));
      this.error.set('');
    } catch (e) {
      this.error.set(e instanceof Error ? e.message : String(e));
    }
  }

  /** The bridges to offer: those installed, and the one chosen even when it is not. */
  protected bridges(s: SettingsView): string[] {
    return s.agentBridge && !s.bridges.includes(s.agentBridge) ? [s.agentBridge, ...s.bridges] : s.bridges;
  }

  protected async setBridge(agentBridge: string): Promise<void> {
    this.saving.set(true);
    try {
      this.settings.set(await this.api.post<SettingsView>('settings', { agentBridge }));
      this.toasts.show(agentBridge ? `Agents are reached through ${agentBridge}` : 'No agent bridge', 'ok');
    } catch (e) {
      this.toasts.show(e instanceof Error ? e.message : String(e), 'bad');
      void this.load();
    } finally {
      this.saving.set(false);
    }
  }

  protected uiSize(e: Event): void { this.prefs.setUiScale(Number((e.target as HTMLInputElement).value)); }
  protected pct(v: number): string { return Math.round(v * 100) + '%'; }

  protected size(e: Event): void { this.prefs.setCodeSize(Number((e.target as HTMLInputElement).value)); }
}
