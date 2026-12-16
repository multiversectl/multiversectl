import { ago, changeSize, isHttpUrl, landedHint } from '../../core/util';
import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, signal, untracked } from '@angular/core';
import { Api } from '../../core/api.service';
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

/** The order last known for each multiverse, so a page opened again shows it at once rather than after asking. */
const known = new Map<string, Order>();
/** Saves go out one after another, so the last one made is the one kept. */
let saving: Promise<unknown> = Promise.resolve();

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
   * The order the person dragged the apps and services into. It is kept on
   * the machine, for the multiverse: every universe of it has the same apps,
   * so each is shown in it, in any browser.
   */
  protected readonly order = signal<Order>(NO_ORDER);
  private readonly api = inject(Api);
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

  /** Counts the orders set here, so an answer to a read made before one of them is not taken over it. */
  private edits = 0;

  private setOrder(o: Order): void {
    this.edits++;
    this.order.set(o);
    known.set(this.store.multiverse(), o);
    void this.saveOrder(this.store.multiverse(), o).catch((err: Error) => this.toasts.show(`The order is not kept: ${err.message}`, 'bad'));
  }

  private saveOrder(multiverse: string, o: Order): Promise<unknown> {
    const next = saving.catch(() => undefined).then(() => this.api.post(`multiverse/order?multiverse=${encodeURIComponent(multiverse)}`, o));
    saving = next;
    return next;
  }

  /** Reads the multiverse's order; one kept by this browser before the machine kept it moves there, once. */
  private async loadOrder(multiverse: string): Promise<void> {
    if (!multiverse) return;
    const key = `overview-order:${multiverse}`;
    const edits = this.edits;
    const mine = (): boolean => this.edits === edits && this.store.multiverse() === multiverse;
    try {
      let o = soundOrder(await this.api.get<unknown>('multiverse/order', { multiverse }));
      const old = soundOrder(readStored(key));
      if (old !== NO_ORDER && o === NO_ORDER) {
        // Kept by this browser before the machine kept it: it moves there, and
        // is let go of here only once it is there. A read-only page shows it.
        o = old;
        if (!this.events.readOnly() && mine()) {
          await this.saveOrder(multiverse, old);
          forget(key);
        }
      } else if (old !== NO_ORDER) {
        forget(key); // the machine has one already, and it is the one shown
      }
      if (!mine()) return; // the person ordered them meanwhile: theirs stands
      known.set(multiverse, o);
      if (!this.held()) this.order.set(o);
    } catch { /* the page orders them itself */ }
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
    effect(() => { const mv = this.store.multiverse(); untracked(() => { this.order.set(known.get(mv) ?? NO_ORDER); void this.loadOrder(mv); }); });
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

function forget(key: string): void {
  try { localStorage.removeItem(key); } catch { /* private mode */ }
}

/** What this browser kept, before the machine kept the order. */
function readStored(key: string): unknown {
  try { return JSON.parse(localStorage.getItem(key) ?? 'null'); } catch { return null; }
}

/** An order as it was read, checked: NO_ORDER when it orders nothing (or is not an order). */
function soundOrder(v: unknown): Order {
  const o = v as Partial<Order> | null;
  if (!o || typeof o !== 'object') return NO_ORDER;
  const names = (x: unknown): x is string[] => Array.isArray(x) && x.every((n) => typeof n === 'string');
  const services: Record<string, string[]> = {};
  for (const [k, list] of Object.entries(o.services ?? {})) if (names(list) && list.length) services[k] = list;
  const apps = names(o.apps) ? o.apps : [];
  return apps.length || Object.keys(services).length ? { apps, services } : NO_ORDER;
}
