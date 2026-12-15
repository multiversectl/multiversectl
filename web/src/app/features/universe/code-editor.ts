import { CSP_NONCE, ChangeDetectionStrategy, Component, DestroyRef, ElementRef, effect, inject, input, model, output, signal, untracked, viewChild } from '@angular/core';
import { RouterLink } from '@angular/router';
import { Api } from '../../core/api.service';
import { Prefs } from '../../core/prefs.service';
import type { CodeMirrorEditor } from './cm-editor';
import { UniverseStore } from './universe.store';

/**
 * The editor for one file, as an IDE's: CodeMirror with the language's colours
 * and indentation, folding, matching brackets, several cursors, search and
 * replace (Ctrl/Cmd+F), Tab that indents, and Ctrl/Cmd+S to save. Loaded only
 * when a file is opened for editing, so the code views stay light. With
 * language servers turned on in Settings, one for the file's language runs in
 * the checkout and gives completion, hover, diagnostics and go-to-definition
 * (F12); the status bar says whether it is there.
 */
@Component({
  selector: 'mv-code-editor',
  imports: [RouterLink],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    <div class="ed" #host [attr.aria-label]="'Edit ' + path()" role="group">
      @if (!ready()) { <p class="loading">Opening the editor…</p> }
    </div>
    <div class="status" role="status">
      <span class="lang">{{ language() || 'Plain text' }}</span>
      <span class="mono">Ln {{ cursor().line }}, Col {{ cursor().col }}@if (cursor().selected) { <span class="muted"> ({{ cursor().selected }} selected)</span> }</span>
      <span class="grow"></span>
      @switch (server().state) {
        @case ('on') { <span class="srv on" [title]="server().detail"><i></i>{{ server().name }}</span> }
        @case ('connecting') { <span class="srv"><i></i>Starting {{ server().name || 'the language server' }}…</span> }
        @case ('off') { <span class="srv muted" [title]="server().detail"><i></i>{{ server().detail }}</span> }
        @default { <a class="srv muted" routerLink="/settings" title="Completion, hover, diagnostics and definitions from a language server on this machine">Language server: off</a> }
      }
      <span class="muted keys">Ctrl+S save · Ctrl+F find · F12 definition</span>
    </div>`,
  styles: `
    :host { display: flex; flex-direction: column; border-top: 1px solid var(--line-soft, var(--line)) }
    .ed { block-size: min(75vh, max(24rem, calc(var(--lines, 30) * var(--code-line, 1.375rem) + 1.5rem))); min-block-size: 12rem; overflow: hidden; background: var(--sunk); resize: vertical }
    .loading { margin: 0; padding: 1rem; color: var(--muted) }
    .status { display: flex; align-items: center; gap: 1rem; padding: .2rem .75rem; font-size: .74rem; color: var(--muted); background: var(--panel); border-top: 1px solid var(--line-soft, var(--line)); min-width: 0; white-space: nowrap }
    .status .lang { color: var(--text) }
    .grow { flex: 1 }
    .srv { display: inline-flex; align-items: center; gap: .35rem; overflow: hidden; text-overflow: ellipsis; min-width: 0; color: inherit }
    .srv i { inline-size: .45rem; block-size: .45rem; border-radius: 50%; background: var(--faint); flex: none }
    .srv.on { color: var(--text) } .srv.on i { background: var(--ok) }
    .keys { overflow: hidden; text-overflow: ellipsis }
    @media (width < 60rem) { .keys { display: none } }`,
})
export class CodeEditor {
  readonly value = model.required<string>();
  readonly path = input('');
  readonly repo = input('');
  readonly save = output<void>();

  private readonly api = inject(Api);
  private readonly prefs = inject(Prefs);
  private readonly store = inject(UniverseStore);
  /** The page's nonce: CodeMirror's styles are a <style> element, which the policy admits only with it. */
  private readonly nonce = inject(CSP_NONCE, { optional: true });
  private readonly host = viewChild.required<ElementRef<HTMLElement>>('host');

  protected readonly ready = signal(false);
  protected readonly language = signal('');
  protected readonly cursor = signal({ line: 1, col: 1, selected: 0 });
  protected readonly server = signal<{ state: '' | 'connecting' | 'on' | 'off'; name?: string; detail?: string }>({ state: '' });
  private editor: CodeMirrorEditor | null = null;
  /** The text the editor last gave out. */
  private emitted = '';

  constructor() {
    let destroyed = false;
    inject(DestroyRef).onDestroy(() => { destroyed = true; this.editor?.destroy(); });
    effect(() => {
      const el = this.host().nativeElement;
      const lines = untracked(this.value).split('\n').length;
      el.style.setProperty('--lines', String(lines));
      untracked(() => void this.open(el, () => destroyed));
    });
    // Text set from outside — a save that came back, a suggestion applied — goes
    // into the editor; what the editor itself just said is not read back.
    effect(() => { const v = this.value(); if (v !== this.emitted) this.editor?.setText(v); });
    // The language server follows the setting.
    effect(() => {
      const on = this.prefs.languageServers();
      untracked(() => { if (this.ready()) void this.languageServer(on); });
    });
  }

  private async open(el: HTMLElement, gone: () => boolean): Promise<void> {
    const { CodeMirrorEditor } = await import('./cm-editor');
    if (gone()) return;
    this.editor = new CodeMirrorEditor({
      parent: el, doc: this.value(), path: this.path(), nonce: this.nonce ?? undefined,
      onChange: (text) => { this.emitted = text; this.value.set(text); },
      onSave: () => this.save.emit(),
      onCursor: (line, col, selected) => this.cursor.set({ line, col, selected }),
    });
    this.ready.set(true);
    this.editor.focus();
    this.language.set(this.editor.language);
    if (this.prefs.languageServers()) void this.languageServer(true);
  }

  private async languageServer(on: boolean): Promise<void> {
    const ed = this.editor;
    if (!ed) return;
    ed.disconnect();
    if (!on) { this.server.set({ state: '' }); return; }
    if (!this.repo()) return;
    const q = { ...this.store.query(), repo: this.repo(), path: this.path() };
    this.server.set({ state: 'connecting' });
    try {
      // The server knows which languages have a server, and which is installed.
      const info = await this.api.get<{ server: string; root: string; languageId: string }>('universe/lsp', q);
      const name = info.server;
      this.server.set({ state: 'connecting', name });
      const url = new URL('/api/universe/lsp?' + new URLSearchParams(q), location.href);
      url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
      await ed.connect({ url: url.href, root: info.root, languageId: info.languageId }, (why) => {
        if (this.editor === ed) this.server.set({ state: 'off', detail: why });
      });
      this.server.set({ state: 'on', name, detail: `${name}, running in ${info.root}` });
    } catch (e) {
      this.server.set({ state: 'off', detail: e instanceof Error ? e.message : String(e) });
    }
  }
}
