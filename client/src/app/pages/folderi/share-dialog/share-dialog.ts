import { Component, ElementRef, OnInit, afterNextRender, computed, inject, input, output, signal } from '@angular/core';
import { apiErrorMessage } from '../../../core/http/api-error';
import { Group, GroupsService } from '../../../core/groups/groups.service';
import { Permission, ResourceType, Share, SharesService } from '../../../core/shares/shares.service';

/** Resurs koji se deli. */
export interface ShareResource {
  id: string;
  name: string;
  type: ResourceType;
}

/** Najveca duzina mejla (RFC 5321) i jednostavna provera oblika. */
const MAX_EMAIL_LEN = 254;
const EMAIL_RE = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

/**
 * Dijalog „Podeli“ (US-37, T-37.5) za folder ili datoteku sa stranice Moji
 * fajlovi: s kim je resurs podeljen, deljenje korisniku (po mejlu) ili grupi
 * koju korisnik poseduje, sa pravom citanja ili izmene, i ukidanje deljenja.
 * Prava proverava Sharing servis; dijalog samo prikazuje njegove greske.
 */
@Component({
  selector: 'app-share-dialog',
  templateUrl: './share-dialog.html',
  styleUrl: './share-dialog.css',
  host: { '(document:keydown.escape)': 'close()' },
})
export class ShareDialog implements OnInit {
  private readonly shares = inject(SharesService);
  private readonly groupsApi = inject(GroupsService);
  private readonly host: ElementRef<HTMLElement> = inject(ElementRef);

  readonly resource = input.required<ShareResource>();
  readonly closed = output<void>();

  protected readonly list = signal<Share[]>([]);
  protected readonly loading = signal(true);
  protected readonly loadError = signal<string | null>(null);
  protected readonly error = signal<string | null>(null);
  protected readonly message = signal<string | null>(null);
  protected readonly busy = signal(false);

  /** Grupe koje korisnik poseduje (samo njima moze da deli). */
  protected readonly groups = signal<Group[]>([]);
  protected readonly mode = signal<'user' | 'group'>('user');
  protected readonly email = signal('');
  protected readonly groupId = signal('');
  protected readonly permission = signal<Permission>('READ');

  /** Direktna deljenja (mogu da se ukinu) i nasledjena sa foldera iznad. */
  protected readonly direct = computed(() => this.list().filter((s) => !s.viaResourceId));
  protected readonly inherited = computed(() => this.list().filter((s) => !!s.viaResourceId));

  constructor() {
    afterNextRender(() => this.host.nativeElement.querySelector<HTMLInputElement>('#share-email')?.focus());
  }

  ngOnInit(): void {
    this.loadShares();
    this.groupsApi.list().subscribe({
      next: (g) => this.groups.set(g.filter((x) => x.role === 'OWNER')),
      error: () => this.groups.set([]), // bez grupa se i dalje deli po mejlu
    });
  }

  private loadShares(): void {
    this.loading.set(true);
    this.shares.list(this.resource().id).subscribe({
      next: (list) => {
        this.list.set(list);
        this.loadError.set(null);
        this.loading.set(false);
      },
      error: (err) => {
        this.loadError.set(apiErrorMessage(err));
        this.loading.set(false);
      },
    });
  }

  protected setMode(mode: 'user' | 'group'): void {
    this.mode.set(mode);
    this.error.set(null);
  }

  protected submit(): void {
    this.error.set(null);
    this.message.set(null);
    let target: { email: string } | { groupId: string };
    let who: string;
    if (this.mode() === 'user') {
      const email = this.email().trim();
      if (!email || email.length > MAX_EMAIL_LEN || !EMAIL_RE.test(email)) {
        this.error.set('Unesi ispravan mejl.');
        return;
      }
      target = { email };
      who = email;
    } else {
      const group = this.groups().find((g) => g.id === this.groupId());
      if (!group) {
        this.error.set('Izaberi grupu.');
        return;
      }
      target = { groupId: group.id };
      who = `grupom ${group.name}`;
    }
    this.busy.set(true);
    this.shares.share(this.resource().id, target, this.permission()).subscribe({
      next: () => {
        this.busy.set(false);
        this.email.set('');
        this.message.set(`Podeljeno sa ${who} (${this.permissionLabel(this.permission())}).`);
        this.loadShares();
      },
      error: (err) => {
        this.busy.set(false);
        this.error.set(apiErrorMessage(err));
      },
    });
  }

  protected revoke(s: Share): void {
    this.error.set(null);
    this.message.set(null);
    this.busy.set(true);
    this.shares.revoke(this.resource().id, s.granteeType, s.granteeId).subscribe({
      next: () => {
        this.busy.set(false);
        this.message.set(`Deljenje sa ${this.label(s)} je ukinuto.`);
        this.loadShares();
      },
      error: (err) => {
        this.busy.set(false);
        this.error.set(apiErrorMessage(err));
      },
    });
  }

  /** Kako se primalac prikazuje: mejl, naziv grupe ili (bez mejla) ID. */
  protected label(s: Share): string {
    if (s.granteeType === 'GROUP') return `grupa ${s.groupName || s.granteeId}`;
    return s.email || s.granteeId;
  }

  protected permissionLabel(p: Permission): string {
    return p === 'WRITE' ? 'čitanje i izmena' : 'samo čitanje';
  }

  protected close(): void {
    this.closed.emit();
  }
}
