import { DestroyRef, Directive, ElementRef, Injector, afterNextRender, inject, output } from '@angular/core';

/**
 * An item moved, by name: it now goes right before `before`, or, at the end
 * of what is in view, right after `after`. Names rather than places, so the
 * move means the same in a list that holds more than is in view.
 */
export interface Move { key: string; before: string | null; after: string | null }

/** A list of names with one of them moved, as a Move says. */
export function moved(list: readonly string[], m: Move): string[] {
  const out = list.filter((k) => k !== m.key);
  const b = m.before === null ? -1 : out.indexOf(m.before);
  const a = m.after === null ? -1 : out.indexOf(m.after);
  out.splice(b >= 0 ? b : a >= 0 ? a + 1 : out.length, 0, m.key);
  return out;
}

/** The Move that puts `key` at `to` in a list of names (`to` counted without it). */
function moveTo(keys: readonly string[], key: string, to: number): Move {
  const rest = keys.filter((k) => k !== key);
  return { key, before: rest[to] ?? null, after: rest[to - 1] ?? null };
}

/** One live region for every list, so a move is said once wherever it happens. */
let region: HTMLElement | null = null;
let sayTimer: ReturnType<typeof setTimeout> | undefined;
function say(text: string): void {
  if (!region) {
    region = document.createElement('div');
    region.className = 'sr-only';
    region.setAttribute('role', 'status');
    document.body.append(region);
  }
  region.textContent = '';
  clearTimeout(sayTimer);
  // A moved handle is focused again, and that is announced too: say the move after it.
  sayTimer = setTimeout(() => { if (region) region.textContent = text; }, 400);
}

const still = (): boolean => matchMedia('(prefers-reduced-motion: reduce)').matches;

/**
 * Lets the person reorder a list by dragging its items, or from the keyboard.
 * The list's items are its children marked `data-reorder="<name>"`; each has a
 * `data-reorder-handle` button to drag, or to press: Space picks the item up,
 * the arrows move it, Space drops it, Escape puts it back.
 *
 * It does not move anything itself. It says when a move begins
 * (`reorderStart`: the owner holds its list still, so nothing reorders it
 * under the pointer), what moved (`reordered`: the owner redraws, tracked by
 * key, so the same elements move and glide to where they land), and how the
 * move ended (`reorderEnd`: true to keep it, false to put everything back).
 * While dragging the item follows the pointer and a line marks where it would
 * go (drawn by `[data-drop]` in styles.css).
 */
@Directive({
  selector: '[mvReorder]',
  host: { '(pointerdown)': 'down($event)', '(keydown)': 'key($event)', '(focusout)': 'blurred($event)' },
})
export class Reorder {
  readonly reorderStart = output<void>();
  readonly reordered = output<Move>();
  readonly reorderEnd = output<boolean>();

  private readonly host: HTMLElement = inject(ElementRef).nativeElement;
  private readonly injector = inject(Injector);

  private drag: {
    item: HTMLElement; handle: HTMLElement; pointer: number; x0: number; y0: number; x: number; y: number;
    scroller: Element; scroll0: number; from: number; to: number; frame: number; last: number;
  } | null = null;
  /** The item picked up from the keyboard, and the list's names as its moves have left them. */
  private grabbed: { item: HTMLElement; handle: HTMLElement; keys: string[] } | null = null;
  /** Keyboard moves still being drawn: the focus lost meanwhile is not a drop. */
  private moving = 0;

  constructor() {
    inject(DestroyRef).onDestroy(() => this.end());
  }

  private items(): HTMLElement[] {
    return [...this.host.children].filter((e): e is HTMLElement => e instanceof HTMLElement && e.hasAttribute('data-reorder'));
  }

  /** The handle an event is on and its item, when both belong to this list (not to a list inside an item). */
  private grip(e: Event): { item: HTMLElement; handle: HTMLElement } | null {
    const handle = (e.target as Element | null)?.closest?.('[data-reorder-handle]') as HTMLElement | null;
    const item = handle?.closest('[data-reorder]') as HTMLElement | null;
    return handle && item && item.parentElement === this.host ? { item, handle } : null;
  }

  private name(item: HTMLElement): string { return item.dataset['reorder'] || 'Item'; }

  // ---- The pointer -------------------------------------------------------

  protected down(e: PointerEvent): void {
    if (e.button !== 0 || this.drag || this.grabbed) return;
    const g = this.grip(e);
    if (!g) return;
    const list = this.items();
    if (list.length < 2) return;
    e.preventDefault();
    g.handle.setPointerCapture(e.pointerId);
    const scroller = scrollerOf(this.host);
    const from = list.indexOf(g.item);
    this.reorderStart.emit();
    this.drag = { ...g, pointer: e.pointerId, x0: e.clientX, y0: e.clientY, x: e.clientX, y: e.clientY, scroller, scroll0: scroller.scrollTop, from, to: from, frame: 0, last: performance.now() };
    for (const a of g.item.getAnimations()) a.finish();
    g.item.classList.add('lifted');
    document.documentElement.classList.add('reordering');
    g.handle.addEventListener('pointermove', this.onMove);
    g.handle.addEventListener('pointerup', this.onUp);
    g.handle.addEventListener('pointercancel', this.onCancel);
    g.handle.addEventListener('lostpointercapture', this.onCancel);
    document.addEventListener('keydown', this.onEscape, true);
    this.drag.frame = requestAnimationFrame(this.scroll);
  }

  private readonly onMove = (e: PointerEvent): void => {
    if (!this.drag || e.pointerId !== this.drag.pointer) return;
    this.drag.x = e.clientX;
    this.drag.y = e.clientY;
    this.follow();
  };
  private readonly onUp = (e: PointerEvent): void => {
    if (this.drag && e.pointerId === this.drag.pointer) this.finish(true);
  };
  private readonly onCancel = (e: PointerEvent): void => {
    if (this.drag && e.pointerId === this.drag.pointer) this.finish(false);
  };
  private readonly onEscape = (e: KeyboardEvent): void => {
    if (this.drag && e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); this.finish(false); say('Move cancelled.'); }
  };

  /**
   * Puts the lifted item under the pointer and works out where it would land.
   * The list may be one column or a grid read row by row: the pointer picks
   * a row, then a place in it — between the cards beside each other, or, in
   * a single column, above or below the card's middle.
   */
  private follow(): void {
    const d = this.drag!;
    const others = this.items().filter((x) => x !== d.item);
    const rects = others.map((x) => x.getBoundingClientRect());
    const box = this.host.getBoundingClientRect();
    const y = Math.min(Math.max(d.y, box.top), box.bottom);
    // Rows: the cards whose tops line up, in reading order.
    const rows: number[][] = [];
    rects.forEach((r, i) => {
      const row = rows[rows.length - 1];
      if (row && Math.abs(rects[row[0]].top - r.top) < 2) row.push(i); else rows.push([i]);
    });
    // A grid by its own columns, not by the cards left in place: with the
    // lifted one out, two side by side leave one, which looks like a column.
    const css = getComputedStyle(this.host);
    const grid = css.display.endsWith('grid') && css.gridTemplateColumns.trim().split(/\s+/).length > 1;
    d.item.style.translate = `${grid ? d.x - d.x0 : 0}px ${d.y - d.y0 + (d.scroller.scrollTop - d.scroll0)}px`;
    const bottom = (row: number[]): number => Math.max(...row.map((i) => rects[i].bottom));
    const row = rows.find((r, n) => y < (rows[n + 1] ? (bottom(r) + rects[rows[n + 1][0]].top) / 2 : Infinity)) ?? rows[rows.length - 1];
    let to: number;
    if (grid) {
      const past = row.find((i) => d.x < rects[i].left + rects[i].width / 2);
      to = past ?? row[row.length - 1] + 1;
    } else {
      to = y < rects[row[0]].top + rects[row[0]].height / 2 ? row[0] : row[0] + 1;
    }
    d.to = to;
    if (to === d.from) { this.host.removeAttribute('data-drop'); return; }
    let line: { x: number; y: number; w: number; h: number };
    if (grid) {
      // An upright line in the gap before the card it goes before, or after the row's last.
      const next = row.includes(to) ? rects[to] : null;
      const r = next ?? rects[to - 1];
      line = { x: next ? r.left - 6 : r.right + 4, y: r.top, w: 3, h: r.height };
    } else {
      const prev = rects[to - 1], next = rects[to];
      const at = prev && next ? (prev.bottom + next.top) / 2 : next ? next.top - 2 : prev.bottom + 2;
      line = { x: box.left, y: at - 1.5, w: box.width, h: 3 };
    }
    this.host.style.setProperty('--drop-x', `${line.x}px`);
    this.host.style.setProperty('--drop-y', `${line.y}px`);
    this.host.style.setProperty('--drop-w', `${line.w}px`);
    this.host.style.setProperty('--drop-h', `${line.h}px`);
    this.host.setAttribute('data-drop', '');
  }

  /** Scrolls while the pointer is near an edge of what scrolls, so far items can be reached. */
  private readonly scroll = (now: number): void => {
    const d = this.drag;
    if (!d) return;
    const dt = Math.min(now - d.last, 50);
    d.last = now;
    const s = d.scroller;
    const r = s === document.scrollingElement ? { top: 0, bottom: innerHeight } : s.getBoundingClientRect();
    const zone = Math.min(d.item.offsetHeight, (r.bottom - r.top) / 3, 80);
    const into = d.y < r.top + zone ? d.y - (r.top + zone) : d.y > r.bottom - zone ? d.y - (r.bottom - zone) : 0;
    if (into) {
      const before = s.scrollTop;
      s.scrollTop += Math.sign(into) * Math.min(Math.abs(into) / zone, 2) * dt * 0.8;
      if (s.scrollTop !== before) this.follow();
    }
    d.frame = requestAnimationFrame(this.scroll);
  };

  private finish(commit: boolean): void {
    const d = this.drag;
    if (!d) return;
    this.drag = null;
    cancelAnimationFrame(d.frame);
    d.handle.removeEventListener('pointermove', this.onMove);
    d.handle.removeEventListener('pointerup', this.onUp);
    d.handle.removeEventListener('pointercancel', this.onCancel);
    d.handle.removeEventListener('lostpointercapture', this.onCancel);
    document.removeEventListener('keydown', this.onEscape, true);
    if (d.handle.hasPointerCapture(d.pointer)) d.handle.releasePointerCapture(d.pointer);
    document.documentElement.classList.remove('reordering');
    this.host.removeAttribute('data-drop');
    const move = commit && d.to !== d.from ? moveTo(this.items().map((x) => this.name(x)), this.name(d.item), d.to) : null;
    this.glide(() => {
      d.item.style.translate = '';
      if (move) this.reordered.emit(move);
      this.reorderEnd.emit(!!move);
    }, !!move, () => d.item.classList.remove('lifted'));
    if (move) say(`${this.name(d.item)} moved to position ${d.to + 1} of ${this.items().length}.`);
  }

  // ---- The keyboard ------------------------------------------------------

  protected key(e: KeyboardEvent): void {
    if (this.drag) return;
    const g = this.grip(e);
    if (!g) return;
    if (e.key === ' ' || e.key === 'Enter') {
      e.preventDefault();
      if (this.grabbed) { this.release(true); return; }
      const keys = this.items().map((x) => this.name(x));
      if (keys.length < 2) return;
      this.grabbed = { ...g, keys };
      this.reorderStart.emit();
      g.handle.setAttribute('aria-pressed', 'true');
      g.item.classList.add('grabbed');
      say(`${this.name(g.item)} picked up, position ${keys.indexOf(this.name(g.item)) + 1} of ${keys.length}. The arrows move it, Space drops it, Escape cancels.`);
    } else if (this.grabbed?.item === g.item && ['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight'].includes(e.key)) {
      e.preventDefault();
      // Where it is, by the directive's own count: a move just made may not be drawn yet.
      const keys = this.grabbed.keys, key = this.name(g.item);
      const at = keys.indexOf(key), to = at + (e.key === 'ArrowUp' || e.key === 'ArrowLeft' ? -1 : 1);
      if (to < 0 || to >= keys.length) return;
      const m = moveTo(keys, key, to);
      this.grabbed.keys = moved(keys, m);
      this.step(() => this.reordered.emit(m), g.handle);
      say(`${key}, position ${to + 1} of ${keys.length}.`);
    } else if (this.grabbed?.item === g.item && e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      this.release(false);
    }
  }

  /** Draws a keyboard move, keeping the focus on the handle that made it. */
  private step(change: () => void, handle: HTMLElement): void {
    this.moving++;
    this.glide(change, true, () => {
      if (document.activeElement !== handle) handle.focus({ preventScroll: true });
      handle.closest('[data-reorder]')?.scrollIntoView({ block: 'nearest' });
      this.moving--;
    });
  }

  /** Ends a keyboard move: kept where it is, or everything put back as it was. */
  private release(keep: boolean): void {
    const g = this.grabbed;
    if (!g) return;
    this.grabbed = null;
    g.handle.removeAttribute('aria-pressed');
    g.item.classList.remove('grabbed');
    const key = this.name(g.item);
    if (keep) {
      this.reorderEnd.emit(true);
      say(`${key} dropped at position ${g.keys.indexOf(key) + 1} of ${g.keys.length}.`);
    } else {
      this.step(() => this.reorderEnd.emit(false), g.handle);
      say(`Move cancelled. ${key} is back where it was.`);
    }
  }

  protected blurred(e: FocusEvent): void {
    if (this.grabbed && !this.moving && e.target === this.grabbed.handle) this.release(true);
  }

  // ---- Moving, seen ------------------------------------------------------

  /**
   * Runs a change that moves items, then slides each from where it was to
   * where it is (FLIP). When the change is drawn later — the owner's order is
   * a signal — the slide waits for that drawing.
   */
  private glide(change: () => void, redrawn: boolean, done: () => void): void {
    const before = new Map(this.items().map((x) => [x, x.getBoundingClientRect()]));
    change();
    const slide = (): void => {
      if (still()) { done(); return; }
      const runs: Animation[] = [];
      for (const [x, was] of before) {
        if (!x.isConnected) continue;
        const now = x.getBoundingClientRect();
        const dx = was.left - now.left, dy = was.top - now.top;
        if (dx || dy) runs.push(x.animate([{ translate: `${dx}px ${dy}px` }, { translate: '0 0' }], { duration: 180, easing: 'cubic-bezier(.2,.7,.3,1)' }));
      }
      if (!runs.length) { done(); return; }
      void Promise.all(runs.map((a) => a.finished.catch(() => undefined))).then(done);
    };
    if (!redrawn) { slide(); return; }
    // After the owner redraws; and should nothing need redrawing, soon anyway.
    let ran = false;
    const once = (): void => { if (!ran) { ran = true; slide(); } };
    afterNextRender(once, { injector: this.injector });
    setTimeout(once, 300);
  }

  private end(): void {
    if (this.drag) this.finish(false);
    this.grabbed = null;
  }
}

/** The nearest ancestor that scrolls vertically, else the page. */
function scrollerOf(el: Element): Element {
  for (let p = el.parentElement; p; p = p.parentElement) {
    const o = getComputedStyle(p).overflowY;
    if ((o === 'auto' || o === 'scroll') && p.scrollHeight > p.clientHeight) return p;
  }
  return document.scrollingElement ?? document.documentElement;
}
