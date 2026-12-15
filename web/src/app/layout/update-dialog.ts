import { ChangeDetectionStrategy, Component, computed, inject } from '@angular/core';
import { Events } from '../core/events.service';
import { brings, rest } from '../core/update-notice';
import { Updater } from '../core/updater.service';
import { CopyButton } from '../shared/ui/copy-button';
import { Icon } from '../shared/ui/icon';
import { Modal } from '../shared/ui/modal';

/** What a newer release brings, and the button that installs it. */
@Component({
  selector: 'mv-update-dialog',
  imports: [Modal, CopyButton, Icon],
  changeDetection: ChangeDetectionStrategy.OnPush,
  template: `
    @if (updater.dialog() && updater.notice(); as n) {
      <mv-modal title="Update multiversectl" (closed)="updater.hide()">
        <p class="versions">
          <span class="mono">{{ n.current }}</span> <mv-icon name="chevron" /> <strong class="mono">{{ n.latest }}</strong>
          @if (brings()) { <span class="muted">{{ brings() }}</span> }
        </p>
        @if (n.highlights?.length) {
          <ul class="fixes">
            @for (f of n.highlights; track f) { <li>{{ f }}</li> }
            @if (rest(); as more) { <li class="muted">{{ more }}</li> }
          </ul>
        }
        @if (events.readOnly()) {
          <p class="muted">This server is read-only, so it cannot update itself. On the machine it runs on:</p>
          <mv-copy text="multiversectl self-update" />
        } @else {
          <p class="muted">The release is downloaded and checked, both programs are replaced, and the web view restarts. This page reloads when it is back. Running universes are not touched.</p>
        }
        <div class="modal-actions">
          <a class="btn ghost" [href]="n.url" target="_blank" rel="noopener noreferrer">Release notes <mv-icon name="external" /></a>
          <span class="grow"></span>
          <button type="button" class="btn ghost" (click)="updater.hide()">Not now</button>
          @if (!events.readOnly()) {
            <button type="button" class="btn primary" [disabled]="updater.running()" (click)="updater.install()">
              <mv-icon name="arrowDown" /> Update and restart
            </button>
          }
        </div>
      </mv-modal>
    }`,
  styles: `
    .versions { display: flex; align-items: center; gap: .625rem; flex-wrap: wrap; margin: 0 0 .75rem; font-size: 1.1rem }
    .fixes { margin: 0 0 .875rem; padding-left: 1.25rem } .fixes li { margin-bottom: .25rem }`,
})
export class UpdateDialog {
  protected readonly updater = inject(Updater);
  protected readonly events = inject(Events);
  protected readonly brings = computed(() => { const n = this.updater.notice(); return n ? brings(n) : ''; });
  protected readonly rest = computed(() => { const n = this.updater.notice(); return n ? rest(n) : null; });
}
