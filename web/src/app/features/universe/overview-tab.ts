import { ago, changeSize, isHttpUrl, landedHint } from '../../core/util';
import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, signal } from '@angular/core';
import { Events } from '../../core/events.service';
import { Toasts } from '../../core/toast.service';
import { Badge } from '../../shared/ui/badge';
import { EmptyState } from '../../shared/ui/empty-state';
import { AppView, Note, UrlView } from '../../core/models';
import { Icon } from '../../shared/ui/icon';
import { PrChip } from '../../shared/ui/pr-chip';
import { RepoChip } from '../../shared/ui/repo-chip';
import { Move, Reorder, moved } from '../../shared/ui/reorder';
import { reasonsFor } from '../fleet/universe-state';
import { UniverseStore } from './universe.store';

const SERVICE_DOT: Record<string, string> = { running: 'ok', stopped: 'warn' };

/** One line of an app's table: a service, and the addresses it answers on. */
interface ServiceRow { name: string; state?: string; detail?: string; published?: string; urls: UrlView[] }

/** A container that stopped badly, in the runtime's own words; a clean exit (a one-shot) is not one. */
const failed = (r: ServiceRow): boolean => r.state === 'stopped' && /^(Exited \([1-9]|Dead|Restarting)/.test(r.detail ?? '');

/** Whether a row earns its place in the table at first sight: it answers on an address, it runs, or it failed. */
const shown = (r: ServiceRow): boolean => r.urls.length > 0 || r.state === 'running' || failed(r);

/** The rows of an app: its services, each with its addresses; an address for a service that is not listed gets a row of its own. */
function rowsOf(a: AppView): ServiceRow[] {
  const urls = a.urls ?? [];
  const rows: ServiceRow[] = (a.services ?? []).map((s) => ({ ...s, urls: urls.filter((x) => x.service === s.name) }));
  const known = new Set(rows.map((r) => r.name));
  for (const name of [...new Set(urls.filter((x) => !known.has(x.service)).map((x) => x.service))]) {
    rows.push({ name, urls: urls.filter((x) => x.service === name) });
  }
  // Addresses first, then what runs without one; what is stopped (a one-shot, say) goes last.
  const rank = (r: ServiceRow): number => (r.urls.length ? 0 : shown(r) ? 1 : 2);
  return rows.sort((a, b) => rank(a) - rank(b));
}

/** The order the person gave the apps, and the services of each; what it does not name keeps its own place after. */
interface Order { apps: string[]; services: Record<string, string[]> }
const NO_ORDER: Order = { apps: [], services: {} };

/** Sorts by a chosen order: what it names first, as named; the rest after, in the order they came. */
function inOrder<T>(xs: T[], key: (x: T) => string, order: readonly string[] | undefined): T[] {
  if (!order?.length) return xs;
  const at = new Map(order.map((k, i) => [k, i]));
  return xs.map((x, i) => ({ x, i, o: at.get(key(x)) ?? order.length + i })).sort((a, b) => a.o - b.o).map((e) => e.x);
}

/** The first thing about a universe: what needs a look, and what runs in it and where to reach it. */
@Component({
  selector: 'mv-overview-tab',
  imports: [Badge, EmptyState, Icon, PrChip, RepoChip, Reorder],
  changeDetection: ChangeDetectionStrategy.OnPush,
  templateUrl: './overview-tab.html',
  styleUrl: './overview-tab.css',
})
export class OverviewTab {
  protected readonly store = inject(UniverseStore);
  protected readonly u = this.store.universe;
  protected readonly reasons = computed(() => { const u = this.u(); return u ? reasonsFor(u, { containers: false }) : []; });
  /**
   * The order the person dragged the apps and services into, kept in this
   * browser for each multiverse: its universes have the same apps.
   */
  protected readonly order = signal<Order>(NO_ORDER);
  private readonly orderKey = computed(() => `overview-order:${this.store.multiverse()}`);
  /**
   * The order while an item is held: it starts as what is on screen, so
   * nothing re-sorts under the person's hand, takes the moves as they come,
   * and is kept — the lists it touched — only when the item is dropped.
   */
  private readonly held = signal<{ order: Order; touched: Set<string> } | null>(null);
  /** Whether the person has ordered anything, so the order can be undone. */
  protected readonly ordered = computed(() => this.order().apps.length > 0 || Object.keys(this.order().services).length > 0);

  /**
   * The apps in the person's order; otherwise those with the most changes
   * first, the manifest's order settling a tie (an unread repository counts
   * for nothing). Within an app: what answers on an address, then what runs,
   * then what is stopped — unless the person ordered them.
   */
  protected readonly apps = computed(() => {
    const order = this.held()?.order ?? this.order();
    const all = (this.u()?.apps ?? []).map((a, i) => {
      const row = this.store.code().get(a.repo);
      const rows = inOrder(rowsOf(a), (r) => r.name, order.services[a.key]);
      const folds = rows.some(shown) && rows.some((r) => !shown(r));
      return { app: a, rows, shownRows: folds ? rows.filter(shown) : rows, hidden: folds ? rows.filter((r) => !shown(r)).length : 0, code: row, branch: a.branch || row?.branch, loc: this.store.places().get(a.repo), size: changeSize(row), i };
    }).sort((a, b) => b.size - a.size || a.i - b.i);
    return inOrder(all, (x) => x.app.key, order.apps);
  });

  /** A move begins: the lists hold still as they are on screen. */
  protected hold(): void {
    if (this.held()) return;
    const apps = this.apps();
    this.held.set({
      order: { apps: apps.map((x) => x.app.key), services: Object.fromEntries(apps.map((x) => [x.app.key, x.rows.map((r) => r.name)])) },
      touched: new Set(),
    });
  }
  /** An app moved; '' names the list of apps among the lists touched. */
  protected moveApp(m: Move): void {
    this.held.update((h) => h && { order: { ...h.order, apps: moved(h.order.apps, m) }, touched: new Set(h.touched).add('') });
  }
  /** A service moved inside its app: among all of its services, the folded ones too. */
  protected moveService(app: string, m: Move): void {
    this.held.update((h) => h && {
      order: { ...h.order, services: { ...h.order.services, [app]: moved(h.order.services[app] ?? [], m) } },
      touched: new Set(h.touched).add(app),
    });
  }
  /** The move ended: what it touched is kept, or all is as it was. */
  protected letGo(keep: boolean): void {
    const h = this.held();
    this.held.set(null);
    if (!h || !keep || !h.touched.size) return;
    const o = this.order();
    const services = { ...o.services };
    for (const k of h.touched) if (k) services[k] = h.order.services[k];
    this.setOrder({ apps: h.touched.has('') ? h.order.apps : o.apps, services });
  }
  protected resetOrder(): void { this.setOrder(NO_ORDER); }

  private setOrder(o: Order): void {
    this.order.set(o);
    try {
      if (o === NO_ORDER) localStorage.removeItem(this.orderKey());
      else localStorage.setItem(this.orderKey(), JSON.stringify(o));
    } catch { /* private mode: the order lasts while the page is open */ }
  }
  /** The apps whose stopped services are listed too. */
  protected readonly expanded = signal<ReadonlySet<string>>(new Set());
  protected toggleMore(key: string): void {
    this.expanded.update((s) => { const n = new Set(s); if (!n.delete(key)) n.add(key); return n; });
  }
  protected readonly webUrl = isHttpUrl;
  protected readonly landedHint = landedHint;

  protected readonly events = inject(Events);
  private readonly toasts = inject(Toasts);
  /** The journal, as the store last read it. */
  protected readonly notes = this.store.notes;
  /** A write is in flight: the form waits rather than queueing a second one. */
  protected readonly saving = signal(false);
  /**
   * The note whose removal has been asked for once, so a stray click loses
   * nothing. It disarms itself, as the restart button on the Services tab
   * does: a row left armed is a row the next click deletes.
   */
  protected readonly removing = signal('');
  private confirmTimer: ReturnType<typeof setTimeout> | undefined;
  protected readonly when = ago;

  constructor() {
    inject(DestroyRef).onDestroy(() => clearTimeout(this.confirmTimer));
    effect(() => this.order.set(readOrder(this.orderKey())));
  }

  /** Adds what the box says, and empties it only once the note is in. */
  protected async add(e: Event, box: HTMLInputElement): Promise<void> {
    e.preventDefault();
    const text = box.value.trim();
    if (!text || this.saving()) return;
    if (await this.write({ action: 'add', text, by: 'web' })) box.value = '';
  }

  /** First click asks, second removes: a journal is somebody's account. */
  protected async remove(n: Note): Promise<void> {
    if (this.removing() !== n.id) {
      this.removing.set(n.id);
      clearTimeout(this.confirmTimer);
      this.confirmTimer = setTimeout(() => { if (this.removing() === n.id) this.removing.set(''); }, 4000);
      return;
    }
    await this.write({ action: 'rm', id: n.id });
  }

  private async write(body: { action: 'add' | 'rm'; id?: string; text?: string; by?: string }): Promise<boolean> {
    this.saving.set(true);
    try {
      await this.store.writeNote(body);
      return true;
    } catch (err) {
      this.toasts.show((err as Error).message, 'bad');
      // The journal may have moved on without this page — a note removed at a
      // terminal is why a removal here fails — so read it again rather than go
      // on showing what is no longer there.
      await this.store.readNotes();
      return false;
    } finally {
      this.removing.set('');
      this.saving.set(false);
    }
  }

  protected dot = (s: string): string => SERVICE_DOT[s] ?? '';
  protected svcTitle(s: { state?: string; detail?: string; published?: string }): string {
    return [s.state, s.detail, s.published && `publishes ${s.published}`].filter(Boolean).join(' · ');
  }
}

/** The order kept for a multiverse, or none when nothing (or nothing sound) is kept. */
function readOrder(key: string): Order {
  try {
    const o = JSON.parse(localStorage.getItem(key) ?? 'null') as Partial<Order> | null;
    const names = (v: unknown): v is string[] => Array.isArray(v) && v.every((x) => typeof x === 'string');
    if (!o || typeof o !== 'object') return NO_ORDER;
    const services: Record<string, string[]> = {};
    for (const [k, v] of Object.entries(o.services ?? {})) if (names(v)) services[k] = v;
    return { apps: names(o.apps) ? o.apps : [], services };
  } catch { return NO_ORDER; }
}
