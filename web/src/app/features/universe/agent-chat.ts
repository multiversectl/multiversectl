import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import { Marked } from 'marked';
import { AgentTurn } from '../../core/models';
import { Icon } from '../../shared/ui/icon';
import { highlightAll, languageOf } from './highlight';

/** A run of the conversation by one side: the person, the web view, or the agent. */
interface Block {
  who: 'user' | 'web' | 'agent';
  at?: string;
  parts: Part[];
}
type Part =
  | { kind: 'md'; html: string }
  | { kind: 'text'; text: string; long: boolean }
  | { kind: 'steps'; tools: AgentTurn[]; failed: number };

const esc = (s: string) => s.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!);

/**
 * Markdown as the agents write it: GitHub's flavour, single line breaks kept,
 * and fenced code coloured by highlight.js (which escapes what it emits) or
 * escaped as it is. The HTML goes in through [innerHTML], which Angular
 * sanitises: an agent's text is never trusted with markup of its own.
 */
const md = new Marked({
  gfm: true,
  breaks: true,
  renderer: {
    code(code: string, info: string | undefined) {
      const lang = (info ?? '').trim().split(/\s+/)[0].toLowerCase();
      const html = (lang && (highlightAll(code, lang) ?? highlightAll(code, languageOf('x.' + lang)))) || esc(code);
      return `<div class="codebox">${lang ? `<div class="lang">${esc(lang)}</div>` : ''}<pre class="code"><code>${html}</code></pre></div>`;
    },
  },
});
const cache = new Map<string, string>();
function render(text: string): string {
  let html = cache.get(text);
  if (html === undefined) {
    html = md.parse(text, { async: false }) as string;
    if (cache.size > 500) cache.clear();
    cache.set(text, html);
  }
  return html;
}

/** The icon for what a tool does, by the names Claude Code and Codex give them. */
function toolIcon(name: string): string {
  const n = name.toLowerCase();
  if (/bash|shell|exec|command|terminal/.test(n)) return 'terminal';
  if (/edit|write|patch|notebook/.test(n)) return 'edit';
  if (/read|view|cat/.test(n)) return 'doc';
  if (/grep|glob|search|find|ls$/.test(n)) return 'search';
  if (/web|fetch|url/.test(n)) return 'external';
  if (/task|agent/.test(n)) return 'agent';
  if (/todo/.test(n)) return 'check';
  return 'chevron';
}

/**
 * An agent's conversation, as a chat: what the person said on the right, the
 * agent's answers on the left in rendered markdown, the tools it used between
 * them as quiet steps (folded when there are many), and what the web view sent
 * set apart, so it reads as where it came from.
 */
@Component({
  selector: 'mv-agent-chat',
  imports: [Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @for (b of blocks(); track $index; let last = $last) {
      @switch (b.who) {
        @case ('user') {
          <div class="turn me">
            <div class="meta"><span>You</span>@if (b.at) { <time [attr.datetime]="b.at">{{ time(b.at) }}</time> }</div>
            @for (p of b.parts; track $index) {
              @if (p.kind === 'md') { <div class="bubble md" [innerHTML]="p.html"></div> }
            }
          </div>
        }
        @case ('web') {
          <div class="turn me">
            <div class="meta"><mv-icon name="comment" /><span>You, from the web view</span>@if (b.at) { <time [attr.datetime]="b.at">{{ time(b.at) }}</time> }</div>
            @for (p of b.parts; track $index) {
              @if (p.kind === 'text') {
                @if (p.long) {
                  <details class="web"><summary>{{ firstLine(p.text) }}</summary><pre>{{ p.text }}</pre></details>
                } @else {
                  <pre class="web">{{ p.text }}</pre>
                }
              }
            }
          </div>
        }
        @default {
          <div class="turn ag">
            <div class="meta"><span class="avatar" [attr.data-tool]="tool()" aria-hidden="true">{{ initial() }}</span><b>{{ tool() || 'agent' }}</b>@if (b.at) { <time [attr.datetime]="b.at">{{ time(b.at) }}</time> }</div>
            <div class="body">
              @for (p of b.parts; track $index; let lastPart = $last) {
                @if (p.kind === 'md') {
                  <div class="md" [innerHTML]="p.html"></div>
                } @else if (p.kind === 'steps') {
                  @if (p.tools.length > 3) {
                    <details class="steps" [open]="last && lastPart && working()">
                      <summary>
                        <span>{{ p.tools.length }} steps</span>
                        @if (p.failed) { <span class="bad">· {{ p.failed }} failed</span> }
                        <span class="peek mono">{{ p.tools[p.tools.length - 1].tool }} {{ p.tools[p.tools.length - 1].text }}</span>
                      </summary>
                      <ul>@for (t of p.tools; track $index) {
                        <li [class.failed]="t.failed"><mv-icon [name]="icon(t)" /><b>{{ t.tool }}</b><span class="mono" [title]="t.text ?? ''">{{ t.text }}</span>@if (t.failed) { <span class="bad">failed</span> }</li>
                      }</ul>
                    </details>
                  } @else {
                    <ul class="steps">
                      @for (t of p.tools; track $index) {
                        <li [class.failed]="t.failed"><mv-icon [name]="icon(t)" /><b>{{ t.tool }}</b><span class="mono" [title]="t.text ?? ''">{{ t.text }}</span>@if (t.failed) { <span class="bad">failed</span> }</li>
                      }
                    </ul>
                  }
                }
              }
              @if (last && working()) { <div class="typing" role="status" aria-label="Working"><i></i><i></i><i></i></div> }
            </div>
          </div>
        }
      }
    } @empty {
      <p class="empty">Nothing said yet.</p>
    }
    @if (working() && blocks().length && blocks()[blocks().length - 1].who !== 'agent') {
      <div class="turn ag"><div class="meta"><span class="avatar" [attr.data-tool]="tool()" aria-hidden="true">{{ initial() }}</span><b>{{ tool() || 'agent' }}</b></div><div class="typing" role="status" aria-label="Working"><i></i><i></i><i></i></div></div>
    }`,
  styles: `
    :host { display: flex; flex-direction: column; gap: .875rem; font-size: .875rem; line-height: 1.55; color: var(--text) }
    .turn { display: flex; flex-direction: column; align-items: stretch; gap: .3rem; min-width: 0 }
    .meta { display: flex; align-items: center; gap: .4rem; font-size: .72rem; color: var(--muted) }
    .meta b { color: var(--text); font-weight: 600; font-size: .78rem }
    time { color: var(--faint); font-variant-numeric: tabular-nums }

    /* The person: on the right, in the accent's tint. */
    .me { align-items: flex-end }
    .me .meta { flex-direction: row }
    .bubble { max-width: min(34rem, 88%); padding: .5rem .8rem; border-radius: 1rem 1rem .3rem 1rem;
      background: color-mix(in oklab, var(--accent) 16%, var(--panel)); border: 1px solid color-mix(in oklab, var(--accent) 35%, transparent) }
    .web { max-width: min(34rem, 92%); margin: 0; padding: .5rem .75rem; border-radius: .75rem .75rem .3rem .75rem; border: 1px dashed color-mix(in oklab, var(--info) 55%, transparent);
      background: color-mix(in oklab, var(--info) 8%, var(--panel)); font: .78rem/1.5 var(--mono); white-space: pre-wrap; overflow-wrap: anywhere; color: var(--muted) }
    details.web summary { cursor: pointer; font-family: var(--sans); color: var(--text) }
    details.web pre { margin: .5rem 0 0; white-space: pre-wrap; font: inherit }

    /* The agent: on the left, its answers as documents under its name. */
    .avatar { display: inline-grid; place-items: center; inline-size: 1.4rem; block-size: 1.4rem; border-radius: 50%; font: 600 .7rem/1 var(--sans); text-transform: uppercase;
      --tone: var(--accent); color: var(--tone); background: color-mix(in oklab, var(--tone) 18%, transparent); box-shadow: inset 0 0 0 1px color-mix(in oklab, var(--tone) 45%, transparent) }
    .avatar[data-tool='claude'] { --tone: var(--warn) }
    .avatar[data-tool='codex'] { --tone: var(--info) }
    .body { display: flex; flex-direction: column; gap: .5rem; padding-left: 1.8rem; min-width: 0; max-width: 100% }
    .body > * { min-width: 0; max-width: 100% }

    /* Tools: quiet steps on a rail, failures in red. */
    .steps { margin: 0; padding: 0 0 0 .6rem; list-style: none; border-left: 2px solid var(--line); font-size: .76rem; color: var(--muted) }
    details.steps { padding: 0 0 0 .6rem }
    details.steps summary { cursor: pointer; display: flex; gap: .4rem; align-items: center; min-width: 0; padding: .1rem 0; list-style: none; border-radius: var(--r-sm, .25rem) }
    details.steps summary::-webkit-details-marker { display: none }
    details.steps summary::before { content: ''; flex: none; inline-size: .4rem; block-size: .4rem; border: solid currentColor; border-width: 0 1.5px 1.5px 0; transform: rotate(-45deg); transition: transform .15s; margin-right: .15rem }
    details.steps[open] summary::before { transform: rotate(45deg) }
    details.steps summary:hover { color: var(--text) }
    details.steps summary:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px }
    details.steps summary .peek { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--faint); min-width: 0 }
    details.steps ul { margin: .25rem 0 0; padding: 0; list-style: none }
    .steps li { display: flex; align-items: center; gap: .4rem; min-width: 0; padding: .12rem 0 }
    .steps li mv-icon { flex: none; color: var(--faint) }
    .steps li b { flex: none; font-weight: 500; color: var(--text) }
    .steps li .mono { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; font-size: .95em }
    .steps li.failed mv-icon, .steps li.failed b { color: var(--bad) }
    .bad { color: var(--bad); flex: none }

    /* Markdown, in the panel's type. */
    .md { min-width: 0; overflow-wrap: anywhere }
    .md ::ng-deep > :first-child { margin-top: 0 } .md ::ng-deep > :last-child { margin-bottom: 0 }
    .md ::ng-deep p { margin: 0 0 .5rem }
    .md ::ng-deep ul, .md ::ng-deep ol { margin: 0 0 .5rem; padding-left: 1.25rem }
    .md ::ng-deep li { margin: .1rem 0 }
    .md ::ng-deep h1, .md ::ng-deep h2, .md ::ng-deep h3, .md ::ng-deep h4 { font-size: .9rem; font-weight: 600; margin: .75rem 0 .35rem }
    .md ::ng-deep a { color: var(--accent); text-underline-offset: 2px }
    .md ::ng-deep strong { font-weight: 600; color: var(--text) }
    .md ::ng-deep :not(pre) > code { font: .86em var(--mono); padding: .05rem .3rem; border-radius: .3rem; background: var(--sunk); border: 1px solid var(--line-soft, var(--line)) }
    .md ::ng-deep .codebox { max-width: 100%; margin: .25rem 0 .5rem; border-radius: var(--r-md); background: var(--sunk); border: 1px solid var(--line); overflow: hidden }
    .md ::ng-deep .codebox .lang { padding: .2rem .75rem; font: .68rem var(--sans); color: var(--faint); border-bottom: 1px solid var(--line); background: color-mix(in oklab, var(--line) 25%, transparent) }
    .md ::ng-deep pre.code { margin: 0; padding: .6rem .75rem; overflow: auto; font: calc(var(--code-size, .875rem) * .88)/1.5 var(--mono) }
    .md ::ng-deep pre.code code { font: inherit; white-space: pre }
    .md ::ng-deep blockquote { margin: 0 0 .5rem; padding-left: .75rem; border-left: 3px solid var(--line); color: var(--muted) }
    .md ::ng-deep table { border-collapse: collapse; font-size: .9em; margin: 0 0 .5rem; display: block; overflow: auto }
    .md ::ng-deep th, .md ::ng-deep td { border: 1px solid var(--line); padding: .25rem .5rem; text-align: left }
    .md ::ng-deep hr { border: 0; border-top: 1px solid var(--line); margin: .75rem 0 }
    .bubble.md ::ng-deep :not(pre) > code { background: color-mix(in oklab, var(--accent) 10%, var(--sunk)) }

    /* highlight.js tokens, as the file view colours them. */
    .md ::ng-deep .hljs-comment, .md ::ng-deep .hljs-quote { color: var(--faint); font-style: italic }
    .md ::ng-deep .hljs-keyword, .md ::ng-deep .hljs-selector-tag, .md ::ng-deep .hljs-literal { color: var(--s9, var(--info)) }
    .md ::ng-deep .hljs-string, .md ::ng-deep .hljs-regexp, .md ::ng-deep .hljs-addition { color: var(--ok) }
    .md ::ng-deep .hljs-number, .md ::ng-deep .hljs-symbol, .md ::ng-deep .hljs-bullet { color: var(--warn) }
    .md ::ng-deep .hljs-title, .md ::ng-deep .hljs-name, .md ::ng-deep .hljs-section { color: var(--accent) }
    .md ::ng-deep .hljs-attr, .md ::ng-deep .hljs-attribute, .md ::ng-deep .hljs-variable { color: var(--info) }
    .md ::ng-deep .hljs-type, .md ::ng-deep .hljs-built_in { color: var(--s7, var(--accent)) }
    .md ::ng-deep .hljs-meta, .md ::ng-deep .hljs-deletion { color: var(--muted) }

    /* Working: three dots, still for those who ask for less motion. */
    .typing { display: inline-flex; gap: .25rem; padding: .35rem .1rem }
    .typing i { inline-size: .4rem; block-size: .4rem; border-radius: 50%; background: var(--muted); animation: blink 1.2s infinite ease-in-out }
    .typing i:nth-child(2) { animation-delay: .15s } .typing i:nth-child(3) { animation-delay: .3s }
    @keyframes blink { 0%, 80%, 100% { opacity: .25; transform: none } 40% { opacity: 1; transform: translateY(-2px) } }
    @media (prefers-reduced-motion: reduce) { .typing i { animation: none; opacity: .6 } }
    .empty { margin: 0; color: var(--muted) }`,
})
export class AgentChat {
  readonly turns = input<AgentTurn[]>([]);
  /** The agent's tool ("claude", "codex"), for its name and colour. */
  readonly tool = input<string>('');
  readonly working = input(false);

  protected readonly initial = computed(() => (this.tool() || 'a').charAt(0));

  protected readonly blocks = computed<Block[]>(() => {
    const out: Block[] = [];
    for (const t of this.turns()) {
      if (t.role === 'user') {
        const text = t.text ?? '';
        if (t.web) out.push({ who: 'web', at: t.at, parts: [{ kind: 'text', text, long: text.split('\n').length > 6 }] });
        else out.push({ who: 'user', at: t.at, parts: [{ kind: 'md', html: render(text) }] });
        continue;
      }
      let b = out[out.length - 1];
      if (!b || b.who !== 'agent') { b = { who: 'agent', at: t.at, parts: [] }; out.push(b); }
      if (t.role === 'agent') {
        b.parts.push({ kind: 'md', html: render(t.text ?? '') });
      } else {
        const last = b.parts[b.parts.length - 1];
        if (last?.kind === 'steps') { last.tools.push(t); if (t.failed) last.failed++; }
        else b.parts.push({ kind: 'steps', tools: [t], failed: t.failed ? 1 : 0 });
      }
    }
    return out;
  });

  protected icon(t: AgentTurn): string { return toolIcon(t.tool ?? ''); }

  protected time(at: string): string {
    const d = new Date(at);
    if (Number.isNaN(d.getTime()) || d.getFullYear() < 2000) return '';
    const sameDay = d.toDateString() === new Date().toDateString();
    return sameDay ? d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : d.toLocaleDateString([], { month: 'short', day: 'numeric' }) + ' ' + d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  }

  protected firstLine(text: string): string { return text.split('\n')[0]; }
}
