import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, computed, effect, inject, signal, untracked, viewChild } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Events } from '../../core/events.service';
import { AgentScreen, AgentView } from '../../core/models';
import { AgoPipe } from '../../shared/ui/ago.pipe';
import { AgentChat } from './agent-chat';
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
  imports: [Icon, Badge, RouterLink, AgoPipe, AgentChat],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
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
              <span class="who"><b>{{ a.tool || 'agent' }}</b>@if (a.as || a.name) { <span class="muted">· {{ a.as || a.name }}</span> }</span>
              @if (a.state) { <mv-badge [tone]="tone(a)">{{ a.state }}</mv-badge> }
              <span class="where muted">
                @if (a.bound) {
                  <span class="bound" [title]="'It said it works in this universe ' + (a.boundAt | ago)"><mv-icon name="link" /> bound</span>
                } @else {
                  <span class="guess" title="Running in this universe's folders; it has not said it works here">by folder</span>
                }
                <span class="src" [title]="source(a)">{{ a.via?.includes('bridge') ? 'herdr' : 'session' }}</span>
                <span class="mono" [title]="a.dir">{{ where(a) }}</span>
              </span>
            </label>
          }
        </div>
      } @else if (agents.view() && !agents.loading()) {
        <p class="muted">No agent is working in this universe. Start Claude Code or Codex in one of its folders, then look again; with <a routerLink="/settings">herdr connected</a>, any agent herdr recognises shows too.</p>
      }
      @if (agents.agents().length && !anyBound()) {
        <p class="muted small">To be sure which agent is which, an agent can say where it works: <code>multiversectl agents bind</code> from its session (the skill tells it to).</p>
      }

      @if (chosen(); as a) {
        @if (!events.readOnly()) {
          <div class="head screen-head">
            <h3>{{ screenFrom() === 'terminal' ? 'Its terminal' : 'Conversation' }}</h3>
            <button type="button" class="btn small ghost icon" (click)="readScreen()" [disabled]="screenLoading()" [attr.aria-busy]="screenLoading()" title="Read it again" aria-label="Read the terminal again"><mv-icon name="refresh" /></button>
          </div>
          <div #screenEl class="screen" [class.chat]="screen()?.from === 'conversation'" tabindex="0" role="log" [attr.aria-label]="screenFrom() === 'terminal' ? 'The agent’s terminal, lately' : 'The conversation, lately'" aria-live="off" (scroll)="scrolled()">
            @if (screen(); as sc) {
              @if (sc.from === 'conversation') {
                <mv-agent-chat [turns]="sc.turns ?? []" [tool]="a.tool ?? ''" [working]="a.state === 'working'" />
              } @else {
                <pre class="term">{{ sc.text || 'Nothing on its screen yet.' }}</pre>
              }
            } @else {
              <p class="muted">{{ screenLoading() ? 'Reading…' : screenError() || 'Nothing yet.' }}</p>
            }
          </div>
        }
      }

      @if (chosen(); as a) {
        <label class="lbl" for="agent-msg">Message</label>
        <textarea id="agent-msg" rows="4" [value]="text()" (input)="text.set($any($event.target).value)" (keydown)="keys($event)"
                  placeholder="Ask, or add to the comments below. Ctrl+Enter sends." [disabled]="events.readOnly()"></textarea>
        @if (a.state === 'blocked') { <p class="warn small">It is waiting on a question in its terminal: answer that first.</p> }
        @if (a.delivery === 'stop') {
          <p class="muted small">Claude Code takes nothing from outside mid-session, so this waits until it next finishes a turn, when its stop hook hands it over (<a routerLink="/settings">Settings</a> has the hook). With herdr connected it is typed in at once.</p>
        }
        <div class="row">
          <button type="button" class="btn small primary" (click)="send(false)" [disabled]="!text().trim() || sending() || events.readOnly()"><mv-icon name="send" /> Send</button>
          <button type="button" class="btn small" (click)="send(true)" [disabled]="!comments.waiting().length || sending() || events.readOnly()"
                  [title]="comments.waiting().length ? 'Send the comments nobody has answered yet, with the message above if there is one' : 'No comment is waiting for an answer'">
            <mv-icon name="comment" /> Send {{ comments.waiting().length || '' }} waiting comment{{ comments.waiting().length === 1 ? '' : 's' }}
          </button>
        </div>
        @if (result(); as r) { <p class="result" [class.bad]="r.bad" role="status">{{ r.text }}</p> }
      }
    `,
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
    .who { grid-area: who; min-width: 0 } .where { grid-area: where; font-size: .76rem }
    .lbl { display: block; font-weight: 500; margin-bottom: .25rem }
    textarea { width: 100%; box-sizing: border-box; font: inherit; padding: .5rem .625rem; border: 1px solid var(--line); border-radius: var(--r-md); background: var(--panel); color: var(--text); resize: vertical;
      field-sizing: content; min-block-size: 4lh; max-block-size: 18lh }
    .row { display: flex; gap: .5rem; flex-wrap: wrap; margin-top: .5rem }
    .result { margin: .625rem 0 0; font-size: .86rem; color: var(--ok) } .result.bad { color: var(--bad) }
    .warn { color: var(--warn) } .small { font-size: .84rem }
    .where { display: flex; gap: .5rem; align-items: center; min-width: 0 }
    .where .mono { overflow: hidden; text-overflow: ellipsis; white-space: nowrap }
    .bound { display: inline-flex; align-items: center; gap: .2rem; color: var(--ok); font-weight: 500; flex: none }
    .guess { flex: none; font-style: italic }
    .src { flex: none; padding: 0 .3rem; border: 1px solid var(--line); border-radius: var(--r-sm, .25rem); font-size: .7rem }
    .screen-head { margin-top: .25rem }
    .screen { margin: 0 0 .75rem; padding: .625rem .75rem; block-size: 55vh; min-block-size: 16rem; overflow: auto; background: var(--sunk); color: var(--text);
      border: 1px solid var(--line); border-radius: var(--r-md); overscroll-behavior: contain }
    .screen.chat { padding: .875rem 1rem; background: color-mix(in oklab, var(--sunk) 60%, var(--panel)) }
    .screen p { margin: 0 }
    .term { margin: 0; font: calc(var(--code-size, .875rem) * .9)/1.45 var(--mono); white-space: pre-wrap; overflow-wrap: anywhere }
    .screen:focus-visible { outline: 2px solid var(--accent); outline-offset: 1px }`,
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

  protected readonly anyBound = computed(() => this.agents.agents().some((a) => a.bound));

  /** The chosen agent's terminal, lately: its side of the conversation. */
  protected readonly screen = signal<AgentScreen | null>(null);
  protected readonly screenError = signal('');
  protected readonly screenLoading = signal(false);
  protected readonly screenFrom = signal<'conversation' | 'terminal'>('conversation');
  private readonly screenEl = viewChild<ElementRef<HTMLElement>>('screenEl');
  /** Whether the reader is at the end of the screen, where new text keeps them. */
  private atEnd = true;

  constructor() {
    // Opening the panel is asking who is there now.
    void this.agents.read();
    effect(() => { if (!this.chosen()) this.pick.set(null); });
    // A new agent chosen: read its screen afresh, from its end.
    effect(() => {
      const id = this.chosen()?.id;
      untracked(() => { this.screen.set(null); this.screenError.set(''); this.atEnd = true; if (id) void this.readScreen(); });
    });
    // While it works, follow it; asked of a terminal manager, so only while the panel is open.
    const timer = setInterval(() => {
      if (this.chosen()?.state === 'working' && document.visibilityState === 'visible') void this.readScreen();
    }, 4000);
    inject(DestroyRef).onDestroy(() => clearInterval(timer));
  }

  protected async readScreen(): Promise<void> {
    const a = this.chosen();
    if (!a || this.events.readOnly() || this.screenLoading()) return;
    this.screenLoading.set(true);
    try {
      const r = await this.agents.screen(a.id);
      if (this.chosen()?.id !== a.id) return;
      this.screen.set(r.from === 'terminal' ? { ...r, text: (r.text ?? '').replace(/\s+$/, '') } : r);
      this.screenFrom.set(r.from);
      this.screenError.set('');
      if (this.atEnd) queueMicrotask(() => requestAnimationFrame(() => { const el = this.screenEl()?.nativeElement; if (el) el.scrollTop = el.scrollHeight; }));
    } catch (e) {
      this.screenError.set(e instanceof Error ? e.message : String(e));
    } finally {
      this.screenLoading.set(false);
    }
  }

  protected scrolled(): void {
    const el = this.screenEl()?.nativeElement;
    if (el) this.atEnd = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
  }

  protected source(a: AgentView): string {
    const v = a.via ?? [];
    if (v.includes('direct') && v.includes('bridge')) return `Its ${a.tool} session, in a herdr pane: messages are typed in at once`;
    if (v.includes('bridge')) return 'Seen by herdr in its pane';
    return `Its own ${a.tool} session on this machine`;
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
      const r = await this.agents.send(a.id, this.text().trim(), waiting);
      const n = this.comments.waiting().length, who = a.tool || 'the agent';
      const what = waiting ? `${n} comment${n === 1 ? '' : 's'}` : 'the message';
      this.result.set({ bad: false, text: r.queued ? `Queued ${what}: ${who} gets it when it next stops.` : waiting ? `Sent ${what} to ${who}.` : `Sent to ${who}.` });
      this.text.set('');
      this.atEnd = true;
      setTimeout(() => void this.readScreen(), 1500);
    } catch (e) {
      this.result.set({ bad: true, text: e instanceof Error ? e.message : String(e) });
    } finally {
      this.sending.set(false);
    }
  }
}
