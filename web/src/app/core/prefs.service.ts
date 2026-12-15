import { Injectable, effect, signal } from '@angular/core';

/** The sizes the code is offered at, in pixels; 14 is where it starts. */
export const CODE_SIZES = { min: 11, max: 22, initial: 14 } as const;
/**
 * How big 1rem is, in pixels: every size on every page (text, spacing, panels,
 * controls) is in rem, so all of it grows with this. 16 is the browser's own.
 */
export const TEXT_SIZES = { min: 12, max: 24, initial: 16 } as const;

/**
 * How this person likes to read: how big 1rem is, and the code's size in it. Kept in this browser, and set on the document as --code-size and
 * --code-line, which every view of code reads.
 */
@Injectable({ providedIn: 'root' })
export class Prefs {
  readonly codeSize = signal(this.read('code-size', CODE_SIZES.initial, CODE_SIZES.min, CODE_SIZES.max));
  readonly textSize = signal(this.read('text-size', TEXT_SIZES.initial, TEXT_SIZES.min, TEXT_SIZES.max));
  /**
   * Whether the editor asks this machine for a language server (completion,
   * hover, diagnostics, definitions). Off until turned on: one runs the
   * project's tooling in the checkout.
   */
  readonly languageServers = signal(this.read('language-servers', 0, 0, 1) === 1);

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
      // The root's size is 1rem. Left to the browser at 16; otherwise set as a
      // share of the browser's own, so a larger default there still counts.
      const px = this.textSize();
      document.documentElement.style.fontSize = px === TEXT_SIZES.initial ? '' : (px / 16) * 100 + '%';
      this.write('text-size', px, TEXT_SIZES.initial);
    });
    try { localStorage.removeItem('ui-scale'); } catch { /* private mode */ }
  }

  setLanguageServers(on: boolean): void {
    this.languageServers.set(on);
    this.write('language-servers', on ? 1 : 0, 0);
  }

  setTextSize(px: number): void {
    this.textSize.set(Math.min(TEXT_SIZES.max, Math.max(TEXT_SIZES.min, Math.round(px))));
  }

  /** The code's size in pixels as it shows now, with the text's size. */
  codePx(): number { return Math.round((this.codeSize() * this.textSize()) / 16); }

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
