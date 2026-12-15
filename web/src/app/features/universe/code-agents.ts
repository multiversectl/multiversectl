import { Injectable, computed, effect, inject, signal, untracked } from '@angular/core';
import { Api } from '../../core/api.service';
import { AgentScreen, AgentsView } from '../../core/models';
import { UniverseStore } from './universe.store';

/**
 * The coding agents working in a universe — found from Claude Code's and Codex's
 * own sessions, and through the agent bridge (herdr) when there is one — and
 * the way to send one a message. Read when the code tab opens and whenever the
 * agents panel does: asking means asking a terminal manager, so not on a timer.
 */
@Injectable()
export class CodeAgents {
  private readonly api = inject(Api);
  private readonly store = inject(UniverseStore);

  readonly view = signal<AgentsView | null>(null);
  readonly error = signal('');
  readonly loading = signal(false);
  readonly agents = computed(() => this.view()?.agents ?? []);
  /** Whether a bridge is chosen at all; null until the first answer. */
  readonly bridged = computed(() => (this.view() ? !!this.view()!.bridge : null));

  constructor() {
    effect(() => {
      this.store.query();
      untracked(() => { this.view.set(null); void this.read(); });
    });
  }

  async read(): Promise<void> {
    const q = this.store.query();
    if (!q.multiverse || !q.universe) return;
    this.loading.set(true);
    try {
      this.view.set(await this.api.get<AgentsView>('universe/agents', q));
      this.error.set('');
    } catch (e) {
      this.error.set(e instanceof Error ? e.message : String(e));
    } finally {
      this.loading.set(false);
    }
  }

  /** The recent text of an agent's terminal: its side of the conversation. */
  screen(id: string, lines = 400): Promise<AgentScreen> {
    return this.api.get('universe/agents/screen', { ...this.store.query(), id, lines: String(lines) });
  }

  /** Takes back a queued message before the agent gets it. */
  unqueue(id: string, message: string): Promise<unknown> {
    return this.api.post('universe/agents', { ...this.store.query(), id, action: 'unqueue', message });
  }

  /** Hands the agent what is queued for it, as one message. */
  flush(id: string): Promise<unknown> {
    return this.api.post('universe/agents', { ...this.store.query(), id, action: 'flush' });
  }

  /** Sends text, or the comments waiting (with the text before them, if any). */
  send(id: string, text: string, waiting = false): Promise<{ sent: boolean; queued?: boolean }> {
    return this.api.post('universe/agents', { ...this.store.query(), id, text, waiting });
  }
}
