import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, computed, effect, inject, signal, untracked, viewChild } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Events } from '../../core/events.service';
import { AgentScreen, AgentView } from '../../core/models';
import { AgoPipe } from '../../shared/ui/ago.pipe';
import { Badge } from '../../shared/ui/badge';
import { Icon } from '../../shared/ui/icon';
import { AgentChat } from './agent-chat';
import { CodeAgents } from './code-agents';
import { CodeComments } from './code-comments';
import { UniverseStore } from './universe.store';

/**
 * The agents working in this universe, and a line to them. One agent at a
 * time: picked from a short list that a search narrows, its conversation
 * taking the height there is, and the message box at the bottom. What is sent
 * while the agent works waits in a queue shown above the box, and goes to it
 * as one message, a list, when it can take it.
 */
@Component({
  selector: 'mv-agent-panel',
  imports: [Icon, Badge, RouterLink, AgoPipe, AgentChat],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @if (agents.view()?.error || agents.error(); as e) { <p class="warn">{{ e }}</p> }

    <div class="picker">
      @if (chosen(); as a) {
        <button type="button" class="current" (click)="choosing.set(!choosing())" [attr.aria-expanded]="choosing()" aria-controls="agent-list"
                [title]="choosing() ? 'Close the list' : 'Pick another agent'">
          <span class="av" [attr.data-tool]="a.tool" aria-hidden="true">{{ (a.tool || 'a').charAt(0) }}</span>
          <span class="who"><b>{{ a.tool || 'agent' }}</b>@if (a.as || a.name) { <span class="muted">{{ a.as || a.name }}</span> }</span>
          @if (a.state) { <mv-badge [tone]="tone(a)">{{ a.state }}</mv-badge> }
          @if (a.bound) {
            <span class="bound" [title]="'It said it works in this universe ' + (a.boundAt | ago)"><mv-icon name="link" /> bound</span>
          } @else {
            <span class="guess" title="Running in this universe's folders; it has not said it works here">by folder</span>
          }
          <span class="src" [title]="source(a)">{{ a.via?.includes('bridge') ? 'herdr' : 'session' }}</span>
          <span class="mono dir" [title]="a.dir">{{ where(a) }}</span>
          @if (agents.agents().length > 1) { <span class="count muted">{{ agents.agents().length }} agents</span> }
          <mv-icon name="chevron" class="chev" />
        </button>
      } @else if (agents.view() && !agents.loading()) {
        <p class="muted none">No agent is working in this universe. Start Claude Code or Codex in one of its folders, then look again; with <a routerLink="/settings">herdr connected</a>, any agent herdr recognises shows too.</p>
      } @else {
        <p class="muted none">Looking for agents…</p>
      }
      <button type="button" class="btn small ghost icon" (click)="agents.read()" [disabled]="agents.loading()" [attr.aria-busy]="agents.loading()" title="Look again" aria-label="Look for agents again"><mv-icon name="refresh" /></button>
    </div>

    @if (choosing()) {
      <div class="choose" id="agent-list">
        <input #q type="search" class="search" placeholder="Search by tool, name, folder or state" aria-label="Search the agents"
               [value]="query()" (input)="query.set(q.value)" (keydown)="listKeys($event)" />
        <ul role="listbox" aria-label="Agents">
          @for (a of found(); track a.id; let i = $index) {
            <li role="option" [attr.aria-selected]="a.id === chosen()?.id" [class.hot]="i === hot()" (click)="choose(a)" (mouseenter)="hot.set(i)">
              <span class="av" [attr.data-tool]="a.tool" aria-hidden="true">{{ (a.tool || 'a').charAt(0) }}</span>
              <b>{{ a.tool || 'agent' }}</b>
              <span class="muted name">{{ a.as || a.name }}</span>
              @if (a.queued?.length) { <span class="q" [title]="a.queued!.length + ' waiting'">{{ a.queued!.length }}</span> }
              @if (a.state) { <mv-badge [tone]="tone(a)">{{ a.state }}</mv-badge> }
              @if (a.bound) { <mv-icon name="link" class="ok" /> }
              <span class="mono dir">{{ where(a) }}</span>
            </li>
          } @empty {
            <li class="muted">No agent matches.</li>
          }
        </ul>
      </div>
    }
    @if (agents.agents().length && !anyBound() && !choosing()) {
      <p class="muted small hint">To be sure which agent is which, an agent says where it works with <code>multiversectl agents bind</code> (the skill tells it to).</p>
    }

    @if (chosen(); as a) {
      @if (!events.readOnly()) {
        <div class="screen-head">
          <span class="label">{{ screenFrom() === 'terminal' ? 'Its terminal' : 'Conversation' }}</span>
          <button type="button" class="btn small ghost icon" (click)="readScreen()" [disabled]="screenLoading()" [attr.aria-busy]="screenLoading()" title="Read it again" aria-label="Read the conversation again"><mv-icon name="refresh" /></button>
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

      <div class="compose">
        @if (a.queued?.length) {
          <section class="queue" aria-label="Waiting to be sent">
            <div class="qhead">
              <span><mv-icon name="send" /> {{ a.queued!.length }} waiting · {{ a.delivery === 'stop' ? 'it gets them when it next stops' : 'they go together when it is free' }}</span>
              @if (a.delivery === 'now') {
                <button type="button" class="btn small ghost" (click)="flush(a)" [disabled]="sending()" title="Send them now, as one message">Send now</button>
              }
            </div>
            <ol>
              @for (m of a.queued; track m.id) {
                <li><span class="qt" [title]="m.text">{{ m.text }}</span><button type="button" class="btn small ghost icon" (click)="unqueue(a, m.id)" title="Take it back" aria-label="Take this message back"><mv-icon name="x" /></button></li>
              }
            </ol>
          </section>
        }
        <textarea id="agent-msg" rows="3" [value]="text()" (input)="text.set($any($event.target).value)" (keydown)="keys($event)" aria-label="Message to the agent"
                  [placeholder]="placeholder(a)" [disabled]="events.readOnly()"></textarea>
        @if (a.state === 'blocked') { <p class="warn small">It is waiting on a question in its terminal: answer that first.</p> }
        <div class="row">
          <button type="button" class="btn small primary" (click)="send(false)" [disabled]="!text().trim() || sending() || events.readOnly()"><mv-icon name="send" /> {{ willQueue(a) ? 'Queue' : 'Send' }}</button>
          <button type="button" class="btn small" (click)="send(true)" [disabled]="!comments.waiting().length || sending() || events.readOnly()"
                  [title]="comments.waiting().length ? 'Send the comments nobody has answered yet, with the message above if there is one' : 'No comment is waiting for an answer'">
            <mv-icon name="comment" /> Send {{ comments.waiting().length || '' }} waiting comment{{ comments.waiting().length === 1 ? '' : 's' }}
          </button>
          @if (result(); as r) { <span class="result" [class.bad]="r.bad" role="status">{{ r.text }}</span> }
          @if (a.delivery === 'stop') {
            <span class="muted small note" title="Claude Code takes nothing from outside mid-session: its stop hook (in Settings) hands it what waits when it finishes a turn. With herdr connected it is typed in at once.">delivered by its <a routerLink="/settings">stop hook</a></span>
          }
        </div>
      </div>
    }
  `,
  styles: `
    :host { flex: 1 1 0; min-block-size: 0; display: flex; flex-direction: column; gap: .625rem }
    p { margin: 0 }
    .warn { color: var(--warn) } .small { font-size: .82rem } .ok { color: var(--ok) }

    .picker { display: flex; align-items: center; gap: .5rem; flex: none }
    .none { flex: 1 }
    .current { flex: 1; min-width: 0; display: flex; align-items: center; gap: .5rem; padding: .4rem .6rem; border: 1px solid var(--line); border-radius: var(--r-md);
      background: var(--panel); color: var(--text); font: inherit; text-align: left; cursor: pointer }
    .current:hover { border-color: color-mix(in oklab, var(--accent) 50%, var(--line)) }
    .current[aria-expanded='true'] { border-color: var(--accent) }
    .current[aria-expanded='true'] .chev { transform: rotate(-90deg) }
    .chev { flex: none; color: var(--muted); transform: rotate(90deg); transition: transform .15s }
    .who { display: flex; gap: .4rem; align-items: baseline; min-width: 0; flex: none; max-width: 40% }
    .who .muted { overflow: hidden; text-overflow: ellipsis; white-space: nowrap }
    .dir { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; flex: 1; font-size: .76rem; color: var(--muted) }
    .count { flex: none; font-size: .76rem }
    .av { flex: none; display: inline-grid; place-items: center; inline-size: 1.4rem; block-size: 1.4rem; border-radius: 50%; font: 600 .7rem/1 var(--sans); text-transform: uppercase;
      --tone: var(--accent); color: var(--tone); background: color-mix(in oklab, var(--tone) 18%, transparent); box-shadow: inset 0 0 0 1px color-mix(in oklab, var(--tone) 45%, transparent) }
    .av[data-tool='claude'] { --tone: var(--warn) } .av[data-tool='codex'] { --tone: var(--info) }
    .bound { display: inline-flex; align-items: center; gap: .2rem; color: var(--ok); font-weight: 500; flex: none; font-size: .78rem }
    .guess { flex: none; font-style: italic; font-size: .78rem; color: var(--muted) }
    .src { flex: none; padding: 0 .3rem; border: 1px solid var(--line); border-radius: var(--r-sm, .25rem); font-size: .7rem; color: var(--muted) }

    .choose { flex: none; border: 1px solid var(--line); border-radius: var(--r-md); background: var(--panel); overflow: hidden }
    .search { width: 100%; box-sizing: border-box; border: 0; border-bottom: 1px solid var(--line); padding: .5rem .7rem; background: transparent; color: var(--text); font: inherit; outline: none }
    .search:focus-visible { box-shadow: inset 0 -2px 0 var(--accent) }
    .choose ul { list-style: none; margin: 0; padding: .25rem; max-block-size: 15rem; overflow: auto }
    .choose li { display: flex; align-items: center; gap: .5rem; padding: .35rem .5rem; border-radius: var(--r-sm, .25rem); cursor: pointer; min-width: 0 }
    .choose li.hot { background: var(--accent-soft) }
    .choose li[aria-selected='true'] b { color: var(--accent) }
    .choose li .name { flex: none; max-width: 30%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap }
    .q { flex: none; min-inline-size: 1.1rem; padding: 0 .3rem; border-radius: 1rem; background: var(--accent); color: var(--panel); font-size: .7rem; text-align: center; font-weight: 600 }
    .hint { flex: none }

    .screen-head { flex: none; display: flex; align-items: center; justify-content: space-between; margin-bottom: -.375rem }
    .label { font-size: .78rem; font-weight: 600; color: var(--muted); text-transform: uppercase; letter-spacing: .04em }
    .screen { flex: 1 1 0; min-block-size: 12rem; padding: .625rem .75rem; overflow: auto; background: var(--sunk); color: var(--text);
      border: 1px solid var(--line); border-radius: var(--r-md); overscroll-behavior: contain }
    .screen.chat { padding: .875rem 1rem; background: color-mix(in oklab, var(--sunk) 60%, var(--panel)) }
    .screen:focus-visible { outline: 2px solid var(--accent); outline-offset: 1px }
    .term { margin: 0; font: calc(var(--code-size, .875rem) * .9)/1.45 var(--mono); white-space: pre-wrap; overflow-wrap: anywhere }

    .compose { flex: none; display: flex; flex-direction: column; gap: .4rem }
    .queue { border: 1px dashed color-mix(in oklab, var(--accent) 50%, var(--line)); border-radius: var(--r-md); padding: .35rem .5rem .4rem; background: color-mix(in oklab, var(--accent) 6%, var(--panel)) }
    .qhead { display: flex; align-items: center; justify-content: space-between; gap: .5rem; font-size: .76rem; color: var(--muted) }
    .qhead span { display: inline-flex; align-items: center; gap: .3rem }
    .queue ol { margin: .2rem 0 0; padding-left: 1.4rem; max-block-size: 7.5rem; overflow: auto; font-size: .84rem }
    .queue li { padding: .05rem 0 }
    .queue li::marker { color: var(--faint) }
    .queue li > * { vertical-align: middle }
    .qt { display: inline-block; max-inline-size: calc(100% - 2rem); overflow: hidden; text-overflow: ellipsis; white-space: nowrap }
    textarea { width: 100%; box-sizing: border-box; font: inherit; padding: .5rem .625rem; border: 1px solid var(--line); border-radius: var(--r-md); background: var(--panel); color: var(--text); resize: vertical;
      field-sizing: content; min-block-size: 3lh; max-block-size: 12lh }
    textarea:focus-visible { outline: 2px solid var(--accent); outline-offset: 0 }
    .row { display: flex; gap: .5rem; align-items: center; flex-wrap: wrap }
    .result { font-size: .82rem; color: var(--ok) } .result.bad { color: var(--bad) }
    .note { margin-left: auto }`,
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

  protected readonly choosing = signal(false);
  protected readonly query = signal('');
  protected readonly hot = signal(0);
  protected readonly found = computed(() => {
    const words = this.query().toLowerCase().split(/\s+/).filter(Boolean);
    return this.agents.agents().filter((a) => {
      const hay = [a.tool, a.name, a.as, a.dir, a.state, a.id, a.bound ? 'bound' : ''].join(' ').toLowerCase();
      return words.every((w) => hay.includes(w));
    });
  });

  /** The chosen agent's side of the conversation, lately. */
  protected readonly screen = signal<AgentScreen | null>(null);
  protected readonly screenError = signal('');
  protected readonly screenLoading = signal(false);
  protected readonly screenFrom = signal<'conversation' | 'terminal'>('conversation');
  private readonly screenEl = viewChild<ElementRef<HTMLElement>>('screenEl');
  private readonly search = viewChild<ElementRef<HTMLInputElement>>('q');
  /** Whether the reader is at the end of the screen, where new text keeps them. */
  private atEnd = true;

  constructor() {
    // Opening the panel is asking who is there now.
    void this.agents.read();
    effect(() => { if (!this.chosen()) this.pick.set(null); });
    effect(() => { this.query(); untracked(() => this.hot.set(0)); });
    // The list opened: the search takes the keys.
    effect(() => this.search()?.nativeElement.focus());
    // A new agent chosen: read its screen afresh, from its end.
    effect(() => {
      const id = this.chosen()?.id;
      untracked(() => { this.screen.set(null); this.screenError.set(''); this.atEnd = true; if (id) void this.readScreen(); });
    });
    // While it works, follow it, and notice when it stops: what waits for it
    // then goes, when it can be handed over from here.
    let was = '';
    effect(() => {
      const a = this.chosen();
      const now = a ? `${a.id}:${a.state}` : '';
      untracked(() => {
        if (a && was === `${a.id}:working` && a.state !== 'working' && a.delivery === 'now' && a.queued?.length) void this.flush(a);
        was = now;
      });
    });
    const timer = setInterval(() => {
      if (this.chosen()?.state !== 'working' || document.visibilityState !== 'visible') return;
      void this.readScreen();
      void this.agents.read();
    }, 4000);
    inject(DestroyRef).onDestroy(() => clearInterval(timer));
  }

  protected choose(a: AgentView): void {
    this.pick.set(a.id);
    this.choosing.set(false);
    this.query.set('');
  }

  protected listKeys(e: KeyboardEvent): void {
    const n = this.found().length;
    if (e.key === 'ArrowDown' && n) { e.preventDefault(); this.hot.set((this.hot() + 1) % n); }
    else if (e.key === 'ArrowUp' && n) { e.preventDefault(); this.hot.set((this.hot() - 1 + n) % n); }
    else if (e.key === 'Enter' && n) { e.preventDefault(); this.choose(this.found()[Math.min(this.hot(), n - 1)]); }
    else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); this.choosing.set(false); }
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

  /** A message waits rather than goes: the agent is busy, cannot be reached now, or others wait before it. */
  protected willQueue(a: AgentView): boolean {
    return a.delivery !== 'now' || a.state === 'working' || !!a.queued?.length;
  }

  protected placeholder(a: AgentView): string {
    return (this.willQueue(a) ? `Queue a message for ${a.tool || 'the agent'}` : `Message ${a.tool || 'the agent'}`) + ' · Ctrl+Enter sends';
  }

  protected keys(e: KeyboardEvent): void {
    if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); void this.send(false); }
  }

  protected async send(waiting: boolean): Promise<void> {
    const a = this.chosen();
    if (!a || this.sending()) return;
    if (!waiting && !this.text().trim()) return;
    await this.act(async () => {
      const r = await this.agents.send(a.id, this.text().trim(), waiting);
      const n = this.comments.waiting().length, who = a.tool || 'the agent';
      const what = waiting ? `${n} comment${n === 1 ? '' : 's'}` : 'the message';
      this.text.set('');
      return r.queued ? `Queued ${what}.` : `Sent ${what} to ${who}.`;
    });
  }

  protected flush(a: AgentView): Promise<void> {
    const n = a.queued?.length ?? 0;
    return this.act(async () => { await this.agents.flush(a.id); return `Sent ${n} message${n === 1 ? '' : 's'} to ${a.tool || 'the agent'}, as one.`; });
  }

  protected unqueue(a: AgentView, id: string): Promise<void> {
    return this.act(async () => { await this.agents.unqueue(a.id, id); return 'Taken back.'; });
  }

  /** Does one thing to the agent, says how it went, and reads the list and the conversation again. */
  private async act(run: () => Promise<string>): Promise<void> {
    this.sending.set(true);
    try {
      this.result.set({ bad: false, text: await run() });
      this.atEnd = true;
      await this.agents.read();
      setTimeout(() => void this.readScreen(), 1500);
    } catch (e) {
      this.result.set({ bad: true, text: e instanceof Error ? e.message : String(e) });
    } finally {
      this.sending.set(false);
    }
  }
}
