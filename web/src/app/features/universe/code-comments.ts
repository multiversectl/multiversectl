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
  quote?: string;
}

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

  add(place: CommentPlace, text: string): Promise<void> {
    return this.write({ action: 'add', ...place, text, by: PAGE_AUTHOR });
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
