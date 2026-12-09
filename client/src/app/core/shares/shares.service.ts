import { Injectable, inject } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { Observable, map } from 'rxjs';
import { ConfigService } from '../config.service';

/** Pravo na podeljeni resurs. */
export type Permission = 'READ' | 'WRITE';

/** Kome je resurs podeljen. */
export type GranteeType = 'USER' | 'GROUP';

/** Tip resursa u Sharing servisu. */
export type ResourceType = 'FOLDER' | 'FILE';

/** Jedno deljenje resursa (GET /api/shares/{resourceId}, POST /api/shares). */
export interface Share {
  resourceId: string;
  granteeType: GranteeType;
  granteeId: string;
  /** Mejl kojim je vlasnik podelio resurs korisniku (vidi samo vlasnik). */
  email?: string;
  /** Naziv grupe, kad je deljeno grupi. */
  groupName?: string;
  permission: Permission;
  grantedBy: string;
  grantedAt: string;
  /** Postoji kad je deljenje nasledjeno sa foldera iznad. */
  viaResourceId?: string;
}

/** Resurs podeljen sa mnom (GET /api/shares/with-me). */
export interface SharedResource {
  id: string;
  type: ResourceType;
  ownerId: string;
  name: string;
  permission: Permission;
  grantedAt: string;
  /** Nazivi grupa preko kojih je podeljeno (prazno: direktno meni). */
  groups?: string[];
}

/** Kome se deli: korisniku po mejlu ili grupi (tacno jedno). */
export type ShareTarget = { email: string } | { groupId: string };

/**
 * Deljenje foldera i datoteka (US-37, T-37.5) preko gateway-a. Deli i ukida
 * samo vlasnik, sto proverava Sharing servis (403/404). ID prijavljenog
 * korisnika postavlja gateway iz tokena.
 */
@Injectable({ providedIn: 'root' })
export class SharesService {
  private readonly http = inject(HttpClient);
  private readonly config = inject(ConfigService);

  private url(path = ''): string {
    return `${this.config.gatewayUrl}/api/shares${path}`;
  }

  /** S kim je moj resurs podeljen (samo vlasnik). */
  list(resourceId: string): Observable<Share[]> {
    return this.http
      .get<{ shares: Share[] | null }>(this.url(`/${encodeURIComponent(resourceId)}`))
      .pipe(map((res) => res?.shares ?? []));
  }

  /** Deli resurs ili menja pravo postojecem deljenju. */
  share(resourceId: string, to: ShareTarget, permission: Permission): Observable<Share> {
    return this.http.post<Share>(this.url(), { resourceId, ...to, permission });
  }

  /** Ukida deljenje korisniku ili grupi. */
  revoke(resourceId: string, granteeType: GranteeType, granteeId: string): Observable<void> {
    const kind = granteeType === 'GROUP' ? 'groups' : 'users';
    return this.http.delete<void>(
      this.url(`/${encodeURIComponent(resourceId)}/${kind}/${encodeURIComponent(granteeId)}`),
    );
  }

  /** Resursi podeljeni sa mnom, direktno i preko grupa. */
  sharedWithMe(): Observable<SharedResource[]> {
    return this.http
      .get<{ items: SharedResource[] | null }>(this.url('/with-me'))
      .pipe(map((res) => res?.items ?? []));
  }
}
