import { Injectable, effect, signal } from '@angular/core';

/** The sizes the code is offered at, in pixels; 14 is where it starts. */
export const CODE_SIZES = { min: 11, max: 22, initial: 14 } as const;
/** The whole page's text, as a share of the browser's own size; 1 is where it starts. */
export const UI_SCALE = { min: 0.75, max: 1.5, step: 0.05, initial: 1 } as const;

/**
 * How this person likes to read: the size of the code and of the interface's
 * text. Kept in this browser, and set on the document as --code-size and
 * --code-line, which every view of code reads.
 */
@Injectable({ providedIn: 'root' })
export class Prefs {
  readonly codeSize = signal(this.read('code-size', CODE_SIZES.initial, CODE_SIZES.min, CODE_SIZES.max));
  readonly uiScale = signal(this.read('ui-scale', UI_SCALE.initial, UI_SCALE.min, UI_SCALE.max));

  constructor() {
    effect(() => {
      const px = this.codeSize();
      const root = document.documentElement.style;
      // In rem, so the code grows with the rest of the page: px is its size at
      // the interface's own 100%.
      root.setProperty('--code-size', px / 16 + 'rem');
      // Lines a little more than half again as tall as the text: dense, still easy to follow.
      root.setProperty('--code-line', (px * 1.6) / 16 + 'rem');
      this.write('code-size', px, CODE_SIZES.initial);
    });
    effect(() => {
      const s = this.uiScale();
      document.documentElement.style.fontSize = s === 1 ? '' : s * 100 + '%';
      this.write('ui-scale', s, 1);
    });
  }

  setUiScale(v: number): void {
    const r = Math.round(v / UI_SCALE.step) * UI_SCALE.step;
    this.uiScale.set(Math.min(UI_SCALE.max, Math.max(UI_SCALE.min, Math.round(r * 100) / 100)));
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
