import { DestroyRef, Directive, ElementRef, Injector, afterNextRender, inject, output } from '@angular/core';

/** An item moved from one place in the list to another; `to` counts in the list as it is after the move. */
export interface Move { from: number; to: number }

/** Moves one entry of a list, as a Move says. */
export function moved<T>(list: readonly T[], m: Move): T[] {
  const out = [...list];
  const [x] = out.splice(m.from, 1);
  out.splice(m.to, 0, x);
  return out;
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
 * It does not move anything itself: it says what moved through `reordered`,
 * the owner changes its order, and the list is drawn again — tracked by key,
 * so the same elements move, keep their state, and glide to where they land.
 * While dragging the item follows the pointer and a line marks where it would
 * go (drawn by `[data-drop]` in styles.css).
 */
@Directive({
  selector: '[mvReorder]',
  host: { '(pointerdown)': 'down($event)', '(keydown)': 'key($event)', '(focusout)': 'blurred($event)' },
})
export class Reorder {
  readonly reordered = output<Move>();

  private readonly host: HTMLElement = inject(ElementRef).nativeElement;
  private readonly injector = inject(Injector);

  private drag: {
    item: HTMLElement; handle: HTMLElement; pointer: number; y0: number; y: number;
    scroller: Element; scroll0: number; from: number; to: number; frame: number; last: number;
  } | null = null;
  private grabbed: { item: HTMLElement; handle: HTMLElement; origin: number } | null = null;
  /** A keyboard move is being drawn: the focus it loses meanwhile is not a drop. */
  private moving = false;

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
    this.drag = { ...g, pointer: e.pointerId, y0: e.clientY, y: e.clientY, scroller, scroll0: scroller.scrollTop, from, to: from, frame: 0, last: performance.now() };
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

  /** Puts the lifted item under the pointer and works out where it would land. */
  private follow(): void {
    const d = this.drag!;
    d.item.style.translate = `0 ${d.y - d.y0 + (d.scroller.scrollTop - d.scroll0)}px`;
    const others = this.items().filter((x) => x !== d.item);
    const box = this.host.getBoundingClientRect();
    const y = Math.min(Math.max(d.y, box.top), box.bottom);
    let to = others.findIndex((x) => { const r = x.getBoundingClientRect(); return r.top + r.height / 2 > y; });
    if (to < 0) to = others.length;
    d.to = to;
    if (to === d.from) { this.host.removeAttribute('data-drop'); return; }
    const prev = others[to - 1]?.getBoundingClientRect();
    const next = others[to]?.getBoundingClientRect();
    const at = prev && next ? (prev.bottom + next.top) / 2 : next ? next.top - 2 : prev!.bottom + 2;
    this.host.style.setProperty('--drop-x', `${box.left}px`);
    this.host.style.setProperty('--drop-w', `${box.width}px`);
    this.host.style.setProperty('--drop-y', `${at}px`);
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
    const move = commit && d.to !== d.from ? { from: d.from, to: d.to } : null;
    this.glide(() => {
      d.item.style.translate = '';
      if (move) this.reordered.emit(move);
    }, !!move, () => d.item.classList.remove('lifted'));
    if (move) say(`${this.name(d.item)} moved to position ${move.to + 1} of ${this.items().length}.`);
  }

  // ---- The keyboard ------------------------------------------------------

  protected key(e: KeyboardEvent): void {
    if (this.drag) return;
    const g = this.grip(e);
    if (!g) return;
    const list = this.items();
    const at = list.indexOf(g.item);
    if (e.key === ' ' || e.key === 'Enter') {
      e.preventDefault();
      if (this.grabbed) { this.drop(); return; }
      if (list.length < 2) return;
      this.grabbed = { ...g, origin: at };
      g.handle.setAttribute('aria-pressed', 'true');
      g.item.classList.add('grabbed');
      say(`${this.name(g.item)} picked up, position ${at + 1} of ${list.length}. Up and down arrows move it, Space drops it, Escape cancels.`);
    } else if (this.grabbed?.item === g.item && (e.key === 'ArrowUp' || e.key === 'ArrowDown')) {
      e.preventDefault();
      const to = at + (e.key === 'ArrowUp' ? -1 : 1);
      if (to < 0 || to >= list.length) return;
      this.step({ from: at, to }, g.handle);
      say(`${this.name(g.item)}, position ${to + 1} of ${list.length}.`);
    } else if (this.grabbed?.item === g.item && e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      const origin = this.grabbed.origin;
      if (origin !== at) this.step({ from: at, to: origin }, g.handle);
      this.release();
      say(`Move cancelled. ${this.name(g.item)} is back at position ${origin + 1}.`);
    }
  }

  /** Moves the picked-up item one place and keeps the focus on its handle. */
  private step(m: Move, handle: HTMLElement): void {
    this.moving = true;
    this.glide(() => this.reordered.emit(m), true, () => {
      if (document.activeElement !== handle) handle.focus({ preventScroll: true });
      handle.closest('[data-reorder]')?.scrollIntoView({ block: 'nearest' });
      this.moving = false;
    });
  }

  private drop(): void {
    const g = this.grabbed;
    if (!g) return;
    const list = this.items();
    this.release();
    say(`${this.name(g.item)} dropped at position ${list.indexOf(g.item) + 1} of ${list.length}.`);
  }

  private release(): void {
    const g = this.grabbed;
    if (!g) return;
    this.grabbed = null;
    g.handle.removeAttribute('aria-pressed');
    g.item.classList.remove('grabbed');
  }

  protected blurred(e: FocusEvent): void {
    if (this.grabbed && !this.moving && e.target === this.grabbed.handle) this.drop();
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
    if (redrawn) afterNextRender(slide, { injector: this.injector });
    else slide();
  }

  private end(): void {
    if (this.drag) this.finish(false);
    this.release();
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
