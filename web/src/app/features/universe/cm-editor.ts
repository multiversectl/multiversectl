// The editor proper, loaded only when a file is opened for editing: CodeMirror,
// with what an IDE's editor has at hand — line numbers, folding, brackets that
// close and match, several cursors, search and replace, the language's own
// indentation and colours — and, when the person turned it on, a language
// server behind it for completion, hover, diagnostics and go-to-definition.
import { autocompletion, closeBrackets, closeBracketsKeymap, completionKeymap } from '@codemirror/autocomplete';
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands';
import {
  HighlightStyle, LanguageDescription, bracketMatching, foldGutter, foldKeymap, indentOnInput, indentUnit, syntaxHighlighting,
} from '@codemirror/language';
import { languages } from '@codemirror/language-data';
import { lintKeymap } from '@codemirror/lint';
import { LSPClient, Transport, languageServerExtensions, languageServerSupport } from '@codemirror/lsp-client';
import { highlightSelectionMatches, searchKeymap } from '@codemirror/search';
import { Compartment, EditorState } from '@codemirror/state';
import {
  EditorView, crosshairCursor, drawSelection, dropCursor, highlightActiveLine, highlightActiveLineGutter,
  highlightSpecialChars, keymap, lineNumbers, rectangularSelection,
} from '@codemirror/view';
import { tags as t } from '@lezer/highlight';

/** Colours from the page's own palette, as the file view's highlighting has them, in both themes. */
const colours = HighlightStyle.define([
  { tag: [t.comment, t.lineComment, t.blockComment, t.docComment], color: 'var(--faint)', fontStyle: 'italic' },
  { tag: [t.keyword, t.controlKeyword, t.moduleKeyword, t.operatorKeyword, t.definitionKeyword, t.modifier, t.bool, t.null, t.self], color: 'var(--s9, var(--info))' },
  { tag: [t.string, t.special(t.string), t.regexp, t.character, t.inserted], color: 'var(--ok)' },
  { tag: [t.number, t.integer, t.float, t.atom, t.escape], color: 'var(--warn)' },
  { tag: [t.function(t.variableName), t.function(t.propertyName), t.definition(t.function(t.variableName)), t.heading, t.className], color: 'var(--accent)' },
  { tag: [t.typeName, t.namespace, t.standard(t.variableName), t.tagName], color: 'var(--s7, var(--accent))' },
  { tag: [t.propertyName, t.attributeName, t.labelName], color: 'var(--info)' },
  { tag: [t.meta, t.annotation, t.processingInstruction, t.deleted, t.punctuation, t.separator], color: 'var(--muted)' },
  { tag: t.invalid, color: 'var(--bad)' },
  { tag: t.link, textDecoration: 'underline' },
  { tag: t.strong, fontWeight: '600' },
  { tag: t.emphasis, fontStyle: 'italic' },
]);

/** The chrome around the text, from the page's variables, so it follows the theme and the text size. */
const look = EditorView.theme({
  '&': { height: '100%', backgroundColor: 'var(--sunk)', color: 'var(--text)', fontSize: 'var(--code-size, .875rem)' },
  '&.cm-focused': { outline: 'none' },
  '.cm-scroller': { fontFamily: 'var(--mono)', lineHeight: 'var(--code-line, 1.375rem)' },
  '.cm-content': { caretColor: 'var(--accent)', padding: '.5rem 0' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--accent)', borderLeftWidth: '2px' },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection':
    { backgroundColor: 'color-mix(in oklab, var(--accent) 28%, transparent) !important' },
  '.cm-activeLine': { backgroundColor: 'color-mix(in oklab, var(--text) 5%, transparent)' },
  '.cm-gutters': { backgroundColor: 'var(--sunk)', color: 'var(--faint)', borderRight: '1px solid var(--line-soft, var(--line))' },
  '.cm-activeLineGutter': { backgroundColor: 'transparent', color: 'var(--text)' },
  '.cm-lineNumbers .cm-gutterElement': { padding: '0 .5rem 0 .75rem', fontSize: '.88em' },
  '.cm-foldGutter .cm-gutterElement': { padding: '0 .25rem', cursor: 'pointer' },
  '.cm-matchingBracket': { backgroundColor: 'color-mix(in oklab, var(--accent) 22%, transparent)', outline: '1px solid color-mix(in oklab, var(--accent) 50%, transparent)' },
  '.cm-nonmatchingBracket': { color: 'var(--bad)' },
  '.cm-selectionMatch': { backgroundColor: 'color-mix(in oklab, var(--warn) 18%, transparent)' },
  '.cm-searchMatch': { backgroundColor: 'color-mix(in oklab, var(--warn) 30%, transparent)' },
  '.cm-searchMatch.cm-searchMatch-selected': { backgroundColor: 'color-mix(in oklab, var(--warn) 55%, transparent)' },
  '.cm-foldPlaceholder': { backgroundColor: 'var(--panel)', border: '1px solid var(--line)', color: 'var(--muted)' },
  '.cm-panels': { backgroundColor: 'var(--panel)', color: 'var(--text)', fontFamily: 'var(--sans)' },
  '.cm-panels.cm-panels-bottom': { borderTop: '1px solid var(--line)' },
  '.cm-panel input, .cm-panel button': { font: 'inherit', fontSize: '.85rem' },
  '.cm-panel input[type=checkbox]': { accentColor: 'var(--accent)' },
  '.cm-textfield': { backgroundColor: 'var(--sunk)', color: 'var(--text)', border: '1px solid var(--line)', borderRadius: '.3rem' },
  '.cm-button': { backgroundImage: 'none', backgroundColor: 'var(--panel)', color: 'var(--text)', border: '1px solid var(--line)', borderRadius: '.3rem' },
  '.cm-tooltip': { backgroundColor: 'var(--panel)', color: 'var(--text)', border: '1px solid var(--line)', borderRadius: '.4rem', boxShadow: '0 .5rem 1.5rem rgb(0 0 0 / .25)' },
  '.cm-tooltip-autocomplete > ul > li': { fontFamily: 'var(--mono)', padding: '.1rem .5rem' },
  '.cm-tooltip-autocomplete > ul > li[aria-selected]': { backgroundColor: 'var(--accent-soft)', color: 'var(--text)' },
  '.cm-tooltip.cm-tooltip-hover, .cm-lsp-documentation': { maxWidth: '40rem', fontFamily: 'var(--sans)', fontSize: '.85rem' },
  '.cm-diagnostic-error': { borderLeftColor: 'var(--bad)' },
  '.cm-diagnostic-warning': { borderLeftColor: 'var(--warn)' },
  '.cm-diagnostic-info, .cm-diagnostic-hint': { borderLeftColor: 'var(--info)' },
});

/** The language id a language server expects for a file, or null when none would be asked for. */
export function serverLanguage(path: string): { lang: string; id: string } | null {
  const ext = path.toLowerCase().split('.').pop() ?? '';
  const m: Record<string, [string, string]> = {
    go: ['go', 'go'], ts: ['typescript', 'typescript'], mts: ['typescript', 'typescript'], cts: ['typescript', 'typescript'], tsx: ['typescript', 'typescriptreact'],
    js: ['javascript', 'javascript'], mjs: ['javascript', 'javascript'], cjs: ['javascript', 'javascript'], jsx: ['javascript', 'javascriptreact'],
    py: ['python', 'python'], rs: ['rust', 'rust'], c: ['c', 'c'], h: ['c', 'c'], cc: ['cpp', 'cpp'], cpp: ['cpp', 'cpp'], hpp: ['cpp', 'cpp'],
    java: ['java', 'java'], rb: ['ruby', 'ruby'], php: ['php', 'php'], yaml: ['yaml', 'yaml'], yml: ['yaml', 'yaml'], json: ['json', 'json'],
    css: ['css', 'css'], scss: ['css', 'scss'], html: ['html', 'html'], sh: ['bash', 'shellscript'], bash: ['bash', 'shellscript'],
  };
  const hit = m[ext];
  return hit ? { lang: hit[0], id: hit[1] } : null;
}

/** A websocket as the LSP client's transport: one JSON message a frame, as the server sends them. */
function socketTransport(url: string, onClose: (why: string) => void): Promise<Transport> {
  return new Promise((resolve, reject) => {
    let handlers: ((m: string) => void)[] = [];
    const sock = new WebSocket(url);
    sock.onmessage = (e) => { for (const h of handlers) h(String(e.data)); };
    sock.onerror = () => reject(new Error('The language server could not be reached.'));
    sock.onclose = (e) => onClose(e.reason || 'The language server stopped.');
    sock.onopen = () => resolve({
      send: (m) => { if (sock.readyState === WebSocket.OPEN) sock.send(m); },
      subscribe: (h) => { handlers.push(h); },
      unsubscribe: (h) => { handlers = handlers.filter((x) => x !== h); },
      close: () => sock.close(),
    } as Transport & { close(): void });
  });
}

export interface EditorOptions {
  parent: HTMLElement;
  doc: string;
  path: string;
  onChange: (text: string) => void;
  onSave: () => void;
  onCursor: (line: number, col: number, selected: number) => void;
  /** The page's CSP nonce, for the <style> element CodeMirror writes its styles in. */
  nonce?: string;
}

export interface LanguageServer {
  /** The websocket's address, with the universe and repository in it. */
  url: string;
  /** The checkout's folder: the workspace's root. */
  root: string;
}

/** An editor in a box, and what can be done to it. */
export class CodeMirrorEditor {
  readonly view: EditorView;
  private readonly lsp = new Compartment();
  /** The language's grammar: it arrives after the editor, loaded on its own. */
  private readonly grammar = new Compartment();
  private client: LSPClient | null = null;
  private transport: (Transport & { close(): void }) | null = null;
  language = '';

  constructor(private readonly o: EditorOptions) {
    const save = keymap.of([{ key: 'Mod-s', preventDefault: true, run: () => { o.onSave(); return true; } }]);
    this.view = new EditorView({
      parent: o.parent,
      state: EditorState.create({
        doc: o.doc,
        extensions: [
          o.nonce ? EditorView.cspNonce.of(o.nonce) : [],
          save,
          lineNumbers(), highlightActiveLineGutter(), foldGutter(), highlightSpecialChars(), history(), drawSelection(), dropCursor(),
          EditorState.allowMultipleSelections.of(true), indentOnInput(), bracketMatching(), closeBrackets(), autocompletion(),
          rectangularSelection(), crosshairCursor(), highlightActiveLine(), highlightSelectionMatches(),
          syntaxHighlighting(colours), look, indentUnit.of(guessIndent(o.doc)), EditorState.tabSize.of(4),
          keymap.of([...closeBracketsKeymap, ...defaultKeymap, ...searchKeymap, ...historyKeymap, ...foldKeymap, ...completionKeymap, ...lintKeymap, indentWithTab]),
          EditorView.updateListener.of((u) => {
            if (u.docChanged) o.onChange(u.state.doc.toString());
            if (u.docChanged || u.selectionSet) {
              const r = u.state.selection.main, line = u.state.doc.lineAt(r.head);
              o.onCursor(line.number, r.head - line.from + 1, Math.abs(r.to - r.from));
            }
          }),
          this.grammar.of([]),
          this.lsp.of([]),
        ],
      }),
    });
    void this.loadLanguage();
  }

  /** The language's grammar, loaded on its own by the file's name. */
  private async loadLanguage(): Promise<void> {
    const d = LanguageDescription.matchFilename(languages, this.o.path.split('/').pop() ?? this.o.path);
    if (!d) return;
    this.language = d.name;
    const support = await d.load();
    this.view.dispatch({ effects: this.grammar.reconfigure(support) });
  }

  /** Puts a text in, as from outside (a save that came back changed): the history keeps it as one step. */
  setText(text: string): void {
    if (text === this.view.state.doc.toString()) return;
    this.view.dispatch({ changes: { from: 0, to: this.view.state.doc.length, insert: text } });
  }

  focus(): void { this.view.focus(); }

  /** Connects a language server for the file; rejects with why it could not. */
  async connect(server: LanguageServer, onClose: (why: string) => void): Promise<void> {
    const lang = serverLanguage(this.o.path);
    if (!lang) throw new Error('No language server is known for this kind of file.');
    const transport = (await socketTransport(server.url, onClose)) as Transport & { close(): void };
    this.transport = transport;
    const root = 'file://' + server.root.replace(/\/$/, '');
    this.client = new LSPClient({ rootUri: root, extensions: languageServerExtensions() }).connect(transport);
    this.view.dispatch({ effects: this.lsp.reconfigure(languageServerSupport(this.client, `${root}/${this.o.path}`, lang.id)) });
  }

  disconnect(): void {
    this.view.dispatch({ effects: this.lsp.reconfigure([]) });
    this.client?.disconnect();
    this.transport?.close();
    this.client = this.transport = null;
  }

  destroy(): void {
    this.disconnect();
    this.view.destroy();
  }
}

/** Two spaces, four, or a tab: whatever the file mostly indents with. */
function guessIndent(text: string): string {
  let tabs = 0, two = 0, four = 0;
  for (const l of text.split('\n', 2000)) {
    if (l.startsWith('\t')) tabs++;
    else if (/^ {4}\S/.test(l)) four++;
    else if (/^ {2}\S/.test(l)) two++;
  }
  return tabs > two + four ? '\t' : two > four ? '  ' : '    ';
}
