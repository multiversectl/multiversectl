import { signal } from '@angular/core';
import { ApiError } from '../../core/api.service';
import { Ops } from '../../core/ops.service';

/**
 * What asking to remove a universe is, whatever surface asks: a yes, and a
 * second, deliberate press when the server refuses over uncommitted work. The
 * dialog on the Settings tab and the box under Delete differ in looks only.
 */
export class RemoveUniverseForm {
  readonly error = signal<string | null>(null);
  readonly force = signal(false);
  readonly busy = signal(false);

  constructor(
    private readonly ops: Ops,
    private readonly multiverse: () => string,
    private readonly universe: () => string,
    private readonly done: () => void,
  ) {}

  reset(): void {
    this.error.set(null);
    this.force.set(false);
  }

  async submit(e: Event): Promise<void> {
    e.preventDefault();
    if (this.busy()) return;
    this.busy.set(true);
    this.error.set(null);
    try {
      await this.ops.run({ action: 'rm', multiverse: this.multiverse(), universe: this.universe(), confirm: this.universe(), force: this.force() });
      this.done();
    } catch (err) {
      if (err instanceof ApiError && err.status === 409 && err.body['dirty']) {
        this.force.set(true);
        this.error.set(`${err.message}. Press the button again to discard it.`);
      } else {
        this.error.set((err as Error).message);
      }
    } finally {
      this.busy.set(false);
    }
  }
}
