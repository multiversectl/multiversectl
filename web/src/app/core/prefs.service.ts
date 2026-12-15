import { Injectable, effect, signal } from '@angular/core';

/** The sizes the code is offered at, in pixels; 14 is where it starts. */
export const CODE_SIZES = { min: 11, max: 22, initial: 14 } as const;
/** The interface's text, as a share of the browser's own size. */
export const UI_SCALES = [
  { value: 0.9375, label: 'Small' },
  { value: 1, label: 'Default' },
  { value: 1.0625, label: 'Large' },
  { value: 1.125, label: 'Larger' },
] as const;

/**
 * How this person likes to read: the size of the code and of the interface's
 * text. Kept in this browser, and set on the document as --code-size and
 * --code-line, which every view of code reads.
 */
@Injectable({ providedIn: 'root' })
export class Prefs {
  readonly codeSize = signal(this.read('code-size', CODE_SIZES.initial, CODE_SIZES.min, CODE_SIZES.max));
  readonly uiScale = signal(this.read('ui-scale', 1, 0.75, 1.5));

  constructor() {
    effect(() => {
      const px = this.codeSize();
      const root = document.documentElement.style;
      root.setProperty('--code-size', px + 'px');
      // Lines a little more than half again as tall as the text: dense, still easy to follow.
      root.setProperty('--code-line', Math.round(px * 1.6) + 'px');
      this.write('code-size', px, CODE_SIZES.initial);
    });
    effect(() => {
      const s = this.uiScale();
      document.documentElement.style.fontSize = s === 1 ? '' : s * 100 + '%';
      this.write('ui-scale', s, 1);
    });
  }

  setCodeSize(px: number): void {
    this.codeSize.set(Math.min(CODE_SIZES.max, Math.max(CODE_SIZES.min, Math.round(px))));
  }

  private read(key: string, fallback: number, min: number, max: number): number {
    try {
      const v = Number(localStorage.getItem(key));
      return localStorage.getItem(key) !== null && v >= min && v <= max ? v : fallback;
    } catch { return fallback; }
  }

  private write(key: string, v: number, initial: number): void {
    try { if (v === initial) localStorage.removeItem(key); else localStorage.setItem(key, String(v)); } catch { /* private mode */ }
  }
}
