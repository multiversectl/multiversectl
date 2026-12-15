import { ChangeDetectionStrategy, Component, computed, effect, inject, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Events } from '../../core/events.service';
import { AgentView } from '../../core/models';
import { Badge } from '../../shared/ui/badge';
import { Icon } from '../../shared/ui/icon';
import { CodeAgents } from './code-agents';
import { CodeComments } from './code-comments';
import { UniverseStore } from './universe.store';

/**
 * The agents working in this universe, and a line to them: a message typed
 * here, or the comments waiting for an answer, goes straight into the agent's
 * session as though typed there. Without a bridge it says how to get one.
 */
@Component({
  selector: 'mv-agent-panel',
  imports: [Icon, Badge, RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @if (agents.bridged() === false) {
      <p>No agent bridge is chosen, so the page cannot reach the agents in your terminals.</p>
      <p class="muted">Choose one in <a routerLink="/settings">Settings</a>: <code>multiversectl-herdr</code> reaches the agents running in herdr (Claude Code, Codex, OpenCode, …).</p>
      <p class="muted">Without one, an agent sees the comments when it runs <code>multiversectl universe comments waiting</code>, which a stop hook can do for it each time it finishes: Settings has the hook for Claude Code.</p>
    } @else {
      <div class="head">
        <h3>Working in {{ store.name() }}</h3>
        <button type="button" class="btn small ghost icon" (click)="agents.read()" [disabled]="agents.loading()" [attr.aria-busy]="agents.loading()" title="Look again" aria-label="Look again"><mv-icon name="refresh" /></button>
      </div>
      @if (agents.view()?.error || agents.error(); as e) {
        <p class="warn">{{ e }}</p>
      }
      @if (agents.agents().length) {
        <div class="list" role="radiogroup" aria-label="Agent to message">
          @for (a of agents.agents(); track a.id) {
            <label class="agent" [class.on]="a.id === chosen()?.id">
              <input type="radio" name="agent" [value]="a.id" [checked]="a.id === chosen()?.id" (change)="pick.set(a.id)" />
              <span class="who"><b>{{ a.tool || 'agent' }}</b>@if (a.name) { <span class="muted">· {{ a.name }}</span> }</span>
              @if (a.state) { <mv-badge [tone]="tone(a)">{{ a.state }}</mv-badge> }
              <span class="where muted mono" [title]="a.dir">{{ where(a) }}</span>
            </label>
          }
        </div>
      } @else if (agents.view() && !agents.loading()) {
        <p class="muted">No agent is running in this universe's folders. Start one in a terminal there, then look again.</p>
      }

      @if (chosen(); as a) {
        <label class="lbl" for="agent-msg">Message</label>
        <textarea id="agent-msg" rows="4" [value]="text()" (input)="text.set($any($event.target).value)" (keydown)="keys($event)"
                  placeholder="Ask, or add to the comments below. Ctrl+Enter sends." [disabled]="events.readOnly()"></textarea>
        @if (a.state === 'blocked') { <p class="warn small">It is waiting on a question in its terminal: answer that first.</p> }
        <div class="row">
          <button type="button" class="btn small primary" (click)="send(false)" [disabled]="!text().trim() || sending() || events.readOnly()"><mv-icon name="send" /> Send</button>
          <button type="button" class="btn small" (click)="send(true)" [disabled]="!comments.waiting().length || sending() || events.readOnly()"
                  [title]="comments.waiting().length ? 'Send the comments nobody has answered yet, with the message above if there is one' : 'No comment is waiting for an answer'">
            <mv-icon name="comment" /> Send {{ comments.waiting().length || '' }} waiting comment{{ comments.waiting().length === 1 ? '' : 's' }}
          </button>
        </div>
        @if (result(); as r) { <p class="result" [class.bad]="r.bad" role="status">{{ r.text }}</p> }
      }
    }`,
  styles: `
    :host { display: block }
    .head { display: flex; align-items: center; justify-content: space-between; gap: .5rem; margin-bottom: .5rem }
    h3 { margin: 0; font-size: .95rem }
    p { margin: 0 0 .625rem }
    .list { display: flex; flex-direction: column; gap: .375rem; margin-bottom: .875rem }
    .agent { display: grid; grid-template-columns: auto 1fr auto; grid-template-areas: "r who st" "r where where"; align-items: center; gap: .125rem .5rem;
      padding: .5rem .625rem; border: 1px solid var(--line); border-radius: var(--r-md); cursor: pointer }
    .agent.on { border-color: var(--accent); background: var(--accent-soft) }
    .agent input { grid-area: r; accent-color: var(--accent) }
    .who { grid-area: who; min-width: 0 } .where { grid-area: where; font-size: .76rem; overflow: hidden; text-overflow: ellipsis; white-space: nowrap }
    .lbl { display: block; font-weight: 500; margin-bottom: .25rem }
    textarea { width: 100%; box-sizing: border-box; font: inherit; padding: .5rem .625rem; border: 1px solid var(--line); border-radius: var(--r-md); background: var(--panel); color: var(--text); resize: vertical;
      field-sizing: content; min-block-size: 4lh; max-block-size: 18lh }
    .row { display: flex; gap: .5rem; flex-wrap: wrap; margin-top: .5rem }
    .result { margin: .625rem 0 0; font-size: .86rem; color: var(--ok) } .result.bad { color: var(--bad) }
    .warn { color: var(--warn) } .small { font-size: .84rem }`,
})
export class AgentPanel {
  protected readonly agents = inject(CodeAgents);
  protected readonly comments = inject(CodeComments);
  protected readonly store = inject(UniverseStore);
  protected readonly events = inject(Events);

  protected readonly pick = signal<string | null>(null);
  protected readonly text = signal('');
  protected readonly sending = signal(false);
  /** What came of the last send, said here: a toast would be under the panel. */
  protected readonly result = signal<{ text: string; bad: boolean } | null>(null);
  /** The agent picked, else the one in focus, else the first. */
  protected readonly chosen = computed(() => {
    const list = this.agents.agents();
    return list.find((a) => a.id === this.pick()) ?? list.find((a) => a.focused) ?? list[0] ?? null;
  });

  constructor() {
    // Opening the panel is asking who is there now.
    void this.agents.read();
    effect(() => { if (!this.chosen()) this.pick.set(null); });
  }

  protected where(a: AgentView): string {
    const dir = this.store.universe()?.dir ?? '';
    return dir && a.dir.startsWith(dir) ? '.' + a.dir.slice(dir.length) : a.dir;
  }

  protected tone(a: AgentView): 'ok' | 'warn' | 'info' | 'mute' {
    return a.state === 'working' ? 'info' : a.state === 'blocked' ? 'warn' : a.state === 'idle' || a.state === 'done' ? 'ok' : 'mute';
  }

  protected keys(e: KeyboardEvent): void {
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); void this.send(false); }
  }

  protected async send(waiting: boolean): Promise<void> {
    const a = this.chosen();
    if (!a || this.sending()) return;
    if (!waiting && !this.text().trim()) return;
    this.sending.set(true);
    try {
      await this.agents.send(a.id, this.text().trim(), waiting);
      const n = this.comments.waiting().length;
      this.result.set({ bad: false, text: waiting ? `Sent ${n} comment${n === 1 ? '' : 's'} to ${a.tool || 'the agent'}.` : `Sent to ${a.tool || 'the agent'}.` });
      this.text.set('');
    } catch (e) {
      this.result.set({ bad: true, text: e instanceof Error ? e.message : String(e) });
    } finally {
      this.sending.set(false);
    }
  }
}
