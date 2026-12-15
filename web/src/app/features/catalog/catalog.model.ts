import { CatalogProgress, NodeView } from '../../core/models';

/** How reading one catalog repository is going, as the server reported it. */
export interface Step { phase: CatalogProgress['phase']; detail?: string; ms?: number; repo: string }

/** Steps and nodes name a repository the same way: by address and, when there is one, ref. */
export const stepKey = (repo: string, ref?: string): string => repo + (ref ? '@' + ref : '');

export function countNodes(n: NodeView): number {
  return 1 + (n.children ?? []).reduce((a, c) => a + countNodes(c), 0);
}

export interface Tally { multiverses: number; catalogs: number; installed: number; stale: number; unavailable: number; ignored: number }

/** What the tree holds, and how much of it could not be read, counted once for the page's summary. */
export function tally(root: NodeView): Tally {
  const t: Tally = { multiverses: 0, catalogs: 0, installed: 0, stale: 0, unavailable: 0, ignored: 0 };
  const walk = (n: NodeView, top: boolean) => {
    // Left out on this machine: not part of what the catalog holds here.
    if (n.ignored) { t.ignored++; return; }
    if (n.kind === 'multiverse') { t.multiverses++; if (n.installedAs) t.installed++; }
    else if (!top) t.catalogs++;
    if (n.unavailable) t.unavailable++;
    else if (n.stale) t.stale++;
    (n.children ?? []).forEach((c) => walk(c, false));
  };
  walk(root, true);
  return t;
}

/** The multiverses under a node (or the node itself), the ones a catalog path installs. */
export function leavesOf(n: NodeView): NodeView[] {
  if (n.ignored || n.unavailable) return [];
  return n.kind === 'multiverse' ? [n] : (n.children ?? []).flatMap(leavesOf);
}

/** Whether a node answers to a filter (already trimmed and lower-cased): by name, path or repository. */
export function matchesFilter(n: NodeView, f: string): boolean {
  return [n.name, n.path, n.repo ?? '', n.loc?.short ?? '', n.within ?? ''].some((s) => s.toLowerCase().includes(f));
}

/** How many nodes answer to a filter, said to a screen reader as it is typed. */
export function countMatches(n: NodeView, f: string): number {
  return (matchesFilter(n, f) ? 1 : 0) + (n.children ?? []).reduce((a, c) => a + countMatches(c, f), 0);
}
