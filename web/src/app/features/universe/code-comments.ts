import { DestroyRef, Injectable, computed, effect, inject, signal, untracked } from '@angular/core';
import { Api } from '../../core/api.service';
import { CommentView } from '../../core/models';
import { UniverseStore } from './universe.store';

/** Who a comment or reply made in the page is by, as an agent reads it. */
export const PAGE_AUTHOR = 'user';

/** What a new comment is about: a file, or some of its lines on one side of a diff. */
export interface CommentPlace {
  repo: string;
  path: string;
  start?: number;
  end?: number;
  side?: 'old' | 'new';
  /** The text the comment is about: the lines, or the part of them selected. */
  quote?: string;
  /** The whole lines, when the quote is only part of them: what a suggestion starts from. */
  lines?: string;
}

/** A comment's text, cut into what was said and the changes suggested in it. */
export type Part = { kind: 'text'; text: string } | { kind: 'suggestion'; code: string };

/** The longest quote the server keeps, in bytes (domain.CommentQuoteLimit). */
const QUOTE_LIMIT = 4096;

const SUGGESTION = /```suggestion[^\n]*\n([\s\S]*?)\n?```/g;

/** The ```suggestion blocks of a comment, GitHub's way of proposing new lines for the ones commented on. */
export function partsOf(text: string): Part[] {
  const out: Part[] = [];
  let at = 0;
  for (const m of text.matchAll(SUGGESTION)) {
    const before = text.slice(at, m.index).trim();
    if (before) out.push({ kind: 'text', text: before });
    out.push({ kind: 'suggestion', code: m[1] });
    at = m.index + m[0].length;
  }
  const rest = text.slice(at).trim();
  if (rest || !out.length) out.push({ kind: 'text', text: rest });
  return out;
}

/** What a file is as the server gives it, for applying a suggestion. */
interface FileNow { text: string; sha256?: string; binary?: boolean; truncated?: boolean }

// Agents answer from a shell, which the page hears nothing of, so the comments
// are read again while the code is on screen. Often enough that a reply shows
// up while somebody is still looking, and no more: it is one small file read.
const EVERY_MS = 8_000;

/**
 * The comments on one universe's code, shared by everything on the code tab:
 * the repository tabs count them, the file tree marks the files that have them,
 * and the diff and the file show them where they belong. Every write answers
 * with all of them, so nothing has to ask again after one.
 */
@Injectable()
export class CodeComments {
  private readonly api = inject(Api);
  private readonly store = inject(UniverseStore);

  readonly all = signal<readonly CommentView[]>([]);
  /** Whether the first read has come back, so "no comments" is not said too early. */
  readonly loaded = signal(false);

  /** The open ones, per repository, for the counter on its tab. */
  readonly openByRepo = computed(() => {
    const m = new Map<string, number>();
    for (const c of this.all()) if (!c.resolved) m.set(c.repo, (m.get(c.repo) ?? 0) + 1);
    return m;
  });

  /**
   * The open comments whose author spoke last: nobody has answered them, or
   * the author came back after an answer. What an agent should be told about,
   * by the same rule as `multiversectl universe comments waiting`.
   */
  readonly waiting = computed(() => this.all().filter((c) => {
    if (c.resolved) return false;
    const last = c.replies?.at(-1);
    return !last || last.by === c.by;
  }));

  constructor() {
    effect(() => {
      this.store.query();
      untracked(() => { this.all.set([]); this.loaded.set(false); void this.read(); });
    });
    const timer = setInterval(() => { if (!document.hidden) void this.read(); }, EVERY_MS);
    inject(DestroyRef).onDestroy(() => clearInterval(timer));
  }

  of(repo: string, path?: string): CommentView[] {
    return this.all().filter((c) => c.repo === repo && (path === undefined || c.path === path));
  }

  /** The open comments of each file of a repository, for the tree. */
  openByFile(repo: string): Map<string, number> {
    const m = new Map<string, number>();
    for (const c of this.all()) if (c.repo === repo && !c.resolved) m.set(c.path, (m.get(c.path) ?? 0) + 1);
    return m;
  }

  async read(): Promise<void> {
    const q = this.store.query();
    if (!q.multiverse || !q.universe) return;
    try {
      const v = await this.api.get<{ comments: CommentView[] }>('universe/comments', q);
      if (!this.store.isCurrent(q)) return;
      const next = v.comments ?? [];
      // Nothing redrawn when nothing changed: a reply being typed keeps its box.
      if (JSON.stringify(next) !== JSON.stringify(this.all())) this.all.set(next);
      this.loaded.set(true);
    } catch {
      // The code is readable without them; the next read tries again.
    }
  }

  /** Says which file a suggestion was applied to, so the diff showing it reads it again. */
  readonly fileChanged = signal<{ repo: string; path: string; n: number } | null>(null);

  /**
   * Writes a suggestion over the lines its comment is on, in the file as it is
   * now, then answers and resolves the comment. Refused when those lines are no
   * longer what was commented on: the agent, or someone, changed them since.
   */
  async apply(c: CommentView, code: string): Promise<void> {
    if (!c.start || c.side === 'old') throw new Error('Only a comment on lines of the file as it is now can have its suggestion applied.');
    const q = { ...this.store.query(), repo: c.repo, file: c.path };
    const now = await this.api.get<FileNow>('universe/file', q);
    if (now.binary || now.truncated) throw new Error(`${c.path} cannot be edited here.`);
    // Each line keeps its own ending: only the lines replaced change.
    const parts = now.text.split(/(\r?\n)/);
    const lines = parts.filter((_, i) => i % 2 === 0), ends = parts.filter((_, i) => i % 2 === 1);
    const end = c.end || c.start;
    if (end > lines.length) throw new Error(`${c.path} is shorter now than when this was commented on: apply it by hand.`);
    const was = lines.slice(c.start - 1, end).join('\n');
    // A quote of whole lines must still be those lines; a quote of a part of them must still be in them.
    if (c.quote && !was.includes(c.quote)) {
      throw new Error(`Lines ${c.start}–${end} of ${c.path} changed since the comment: apply it by hand.`);
    }
    const eol = ends[c.start - 1] ?? ends.at(-1) ?? '\n';
    const fresh = code.split('\n');
    lines.splice(c.start - 1, end - c.start + 1, ...fresh);
    ends.splice(c.start - 1, end - c.start + 1, ...fresh.map(() => eol));
    // The last line's ending, when the replaced lines were the file's last, is what the file had.
    const text = lines.map((l, i) => l + (i < lines.length - 1 ? (ends[i] ?? eol) : '')).join('');
    await this.api.post('universe/file', { ...q, text, sha256: now.sha256 ?? '' });
    await this.write({ action: 'reply', id: c.id, text: 'Applied the suggestion.', by: PAGE_AUTHOR });
    await this.write({ action: 'resolve', id: c.id, by: PAGE_AUTHOR });
    this.fileChanged.set({ repo: c.repo, path: c.path, n: (this.fileChanged()?.n ?? 0) + 1 });
  }

  add(place: CommentPlace, text: string): Promise<void> {
    const { lines: _whole, quote, ...where } = place;
    // A quote longer than the server keeps is left to it: it quotes the file itself.
    return this.write({ action: 'add', ...where, ...(quote && new TextEncoder().encode(quote).length <= QUOTE_LIMIT ? { quote } : {}), text, by: PAGE_AUTHOR });
  }
  reply(id: string, text: string): Promise<void> { return this.write({ action: 'reply', id, text, by: PAGE_AUTHOR }); }
  resolve(id: string): Promise<void> { return this.write({ action: 'resolve', id, by: PAGE_AUTHOR }); }
  reopen(id: string): Promise<void> { return this.write({ action: 'reopen', id }); }
  remove(id: string): Promise<void> { return this.write({ action: 'rm', id }); }

  private async write(body: Record<string, unknown>): Promise<void> {
    const q = this.store.query();
    const v = await this.api.post<{ comments: CommentView[] }>('universe/comments', { ...q, ...body });
    if (this.store.isCurrent(q)) this.all.set(v.comments ?? []);
  }
}
