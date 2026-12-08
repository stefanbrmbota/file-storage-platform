import { Component, OnInit, computed, inject, signal } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { Group, GroupDetails, GroupMember, GroupsService } from '../../core/groups/groups.service';
import { apiErrorMessage } from '../../core/http/api-error';

/** Isto kao na serveru: naziv grupe ima od 1 do 100 znakova. */
export const MAX_GROUP_NAME = 100;
/** Ista gornja granica kao za mejl na serveru. */
const MAX_EMAIL = 254;

/** Jasnije poruke za greske Sharing servisa kod dodavanja clana (T-36.4). */
const MEMBER_ERRORS: Record<string, string> = {
  'korisnik nije pronadjen': 'Ne postoji aktivan nalog sa tim mejlom.',
  'neispravan clan grupe': 'Ti si vlasnik grupe, ne možeš sebe da dodaš kao člana.',
  'neispravan email': 'Unesi ispravan mejl.',
};

/** Format datuma, npr. "8. dec 2026.". */
const dateFormat = new Intl.DateTimeFormat('sr-Latn-RS', { dateStyle: 'medium' });

/**
 * Grupe korisnika (US-36, T-36.5): lista mojih grupa (vlasnik ili clan),
 * pravljenje grupe i, za izabranu grupu, lista clanova. Vlasnik dodaje clana
 * po mejlu i uklanja ga; clan grupu samo vidi. Greske servisa (npr. nepoznat
 * mejl) se prikazuju na stranici, uz formu na koju se odnose.
 */
@Component({
  selector: 'app-grupe',
  imports: [],
  templateUrl: './grupe.html',
  styleUrl: './grupe.css',
})
export class Grupe implements OnInit {
  private readonly groups = inject(GroupsService);

  protected readonly maxName = MAX_GROUP_NAME;

  // Lista grupa.
  protected readonly items = signal<Group[]>([]);
  protected readonly loading = signal(true);
  protected readonly listError = signal<string | null>(null);

  // Nova grupa.
  protected readonly newName = signal('');
  protected readonly creating = signal(false);
  protected readonly createError = signal<string | null>(null);

  // Izabrana grupa.
  protected readonly selectedId = signal<string | null>(null);
  protected readonly selected = signal<GroupDetails | null>(null);
  protected readonly detailLoading = signal(false);
  protected readonly detailError = signal<string | null>(null);
  protected readonly isOwner = computed(() => this.selected()?.role === 'OWNER');

  // Dodavanje i uklanjanje clana.
  protected readonly email = signal('');
  protected readonly adding = signal(false);
  protected readonly memberError = signal<string | null>(null);
  protected readonly memberInfo = signal<string | null>(null);
  protected readonly removing = signal<string | null>(null);

  ngOnInit(): void {
    this.loadList();
  }

  protected loadList(): void {
    this.loading.set(true);
    this.listError.set(null);
    this.groups.list().subscribe({
      next: (list) => {
        this.items.set(list);
        this.loading.set(false);
      },
      error: (err: unknown) => {
        this.listError.set(apiErrorMessage(err));
        this.loading.set(false);
      },
    });
  }

  protected onName(event: Event): void {
    this.newName.set((event.target as HTMLInputElement).value);
  }

  protected onEmail(event: Event): void {
    this.email.set((event.target as HTMLInputElement).value);
  }

  protected create(): void {
    if (this.creating()) {
      return;
    }
    const name = this.newName().trim();
    if (name === '' || [...name].length > MAX_GROUP_NAME) {
      this.createError.set(`Naziv grupe mora imati od 1 do ${MAX_GROUP_NAME} znakova.`);
      return;
    }
    this.creating.set(true);
    this.createError.set(null);
    this.groups.create(name).subscribe({
      next: (g) => {
        this.creating.set(false);
        this.newName.set('');
        this.items.update((list) => [{ ...g, memberCount: g.memberCount ?? 0 }, ...list]);
        this.select(g.id);
      },
      error: (err: unknown) => {
        this.creating.set(false);
        this.createError.set(apiErrorMessage(err));
      },
    });
  }

  protected select(groupId: string): void {
    this.selectedId.set(groupId);
    this.selected.set(null);
    this.email.set('');
    this.memberError.set(null);
    this.memberInfo.set(null);
    this.loadDetails(groupId);
  }

  protected addMember(): void {
    const g = this.selected();
    if (!g || this.adding()) {
      return;
    }
    const email = this.email().trim();
    if (email.length > MAX_EMAIL || !/^[^\s@]+@[^\s@]+$/.test(email)) {
      this.memberError.set('Unesi ispravan mejl.');
      this.memberInfo.set(null);
      return;
    }
    this.adding.set(true);
    this.memberError.set(null);
    this.memberInfo.set(null);
    this.groups.addMember(g.id, email).subscribe({
      next: () => {
        this.adding.set(false);
        this.email.set('');
        this.memberInfo.set(`Korisnik ${email} je u grupi.`);
        this.loadDetails(g.id);
      },
      error: (err: unknown) => {
        this.adding.set(false);
        this.memberError.set(this.memberErrorText(err));
      },
    });
  }

  protected removeMember(m: GroupMember): void {
    const g = this.selected();
    if (!g || this.removing()) {
      return;
    }
    this.removing.set(m.userId);
    this.memberError.set(null);
    this.memberInfo.set(null);
    this.groups.removeMember(g.id, m.userId).subscribe({
      next: () => {
        this.removing.set(null);
        this.memberInfo.set(`${this.memberLabel(m)} više nije u grupi.`);
        this.loadDetails(g.id);
      },
      error: (err: unknown) => {
        this.removing.set(null);
        this.memberError.set(apiErrorMessage(err));
        if (err instanceof HttpErrorResponse && err.status === 404) {
          this.loadDetails(g.id); // clan je vec uklonjen (npr. iz drugog taba)
        }
      },
    });
  }

  /** "1 član", "2 člana", "5 članova" (srpska mnozina). */
  protected countLabel(n: number): string {
    const d = n % 10;
    const dd = n % 100;
    if (d === 1 && dd !== 11) {
      return `${n} član`;
    }
    if (d >= 2 && d <= 4 && (dd < 12 || dd > 14)) {
      return `${n} člana`;
    }
    return `${n} članova`;
  }

  /** Mejl clana, a za clana bez sacuvanog mejla skraceni ID. */
  protected memberLabel(m: GroupMember): string {
    return m.email || `Korisnik ${m.userId.slice(0, 8)}…`;
  }

  protected formatDate(iso: string): string {
    const d = new Date(iso);
    return isNaN(d.getTime()) ? '' : dateFormat.format(d);
  }

  private loadDetails(groupId: string): void {
    this.detailLoading.set(true);
    this.detailError.set(null);
    this.groups.get(groupId).subscribe({
      next: (g) => {
        if (this.selectedId() !== groupId) {
          return; // u medjuvremenu je izabrana druga grupa
        }
        this.selected.set(g);
        this.detailLoading.set(false);
        // Broj clanova u listi prati stvarno stanje.
        this.items.update((list) =>
          list.map((x) => (x.id === g.id ? { ...x, memberCount: g.members.length } : x)),
        );
      },
      error: (err: unknown) => {
        if (this.selectedId() !== groupId) {
          return;
        }
        this.selected.set(null);
        this.detailLoading.set(false);
        this.detailError.set(apiErrorMessage(err));
        if (err instanceof HttpErrorResponse && err.status === 404) {
          this.loadList(); // grupa vise ne postoji ili korisnik vise nije clan
        }
      },
    });
  }

  private memberErrorText(err: unknown): string {
    const message = apiErrorMessage(err);
    return MEMBER_ERRORS[message] ?? message;
  }
}
