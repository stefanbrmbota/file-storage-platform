import { Injectable, inject } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { Observable, map } from 'rxjs';
import { ConfigService } from '../config.service';

/** Uloga prijavljenog korisnika u grupi. */
export type GroupRole = 'OWNER' | 'MEMBER';

/** Grupa iz liste (GET /api/groups). */
export interface Group {
  id: string;
  name: string;
  ownerId: string;
  /** ISO vreme pravljenja. */
  createdAt: string;
  memberCount: number;
  role: GroupRole;
}

/** Clan grupe; email (kojim ga je vlasnik dodao) dobija samo vlasnik. */
export interface GroupMember {
  userId: string;
  email?: string;
  addedAt: string;
}

/** Grupa sa clanovima (GET /api/groups/{id}). */
export interface GroupDetails extends Group {
  members: GroupMember[];
}

/**
 * Grupe korisnika (US-36, T-36.5) preko gateway-a. ID prijavljenog korisnika
 * se ne salje: gateway ga postavlja iz tokena (X-User-ID). Clanove menja samo
 * vlasnik, sto proverava Sharing servis (403/404). Koristi ga i deljenje sa
 * grupom (US-37).
 */
@Injectable({ providedIn: 'root' })
export class GroupsService {
  private readonly http = inject(HttpClient);
  private readonly config = inject(ConfigService);

  private url(path = ''): string {
    return `${this.config.gatewayUrl}/api/groups${path}`;
  }

  /** Grupe koje korisnik poseduje ili u kojima je clan, od najnovije. */
  list(): Observable<Group[]> {
    return this.http
      .get<{ groups: Group[] | null }>(this.url())
      .pipe(map((res) => res?.groups ?? []));
  }

  /** Nova grupa; prijavljeni korisnik postaje vlasnik. */
  create(name: string): Observable<Group> {
    return this.http.post<Group>(this.url(), { name });
  }

  /** Grupa sa clanovima (vlasnik ili clan). */
  get(groupId: string): Observable<GroupDetails> {
    return this.http
      .get<GroupDetails>(this.url(`/${encodeURIComponent(groupId)}`))
      .pipe(map((g) => ({ ...g, members: g.members ?? [] })));
  }

  /** Dodaje clana po mejlu (samo vlasnik); vraca ID dodatog korisnika. */
  addMember(groupId: string, email: string): Observable<string> {
    return this.http
      .post<{ userId: string }>(this.url(`/${encodeURIComponent(groupId)}/members`), { email })
      .pipe(map((res) => res.userId));
  }

  /** Uklanja clana iz grupe (samo vlasnik). */
  removeMember(groupId: string, userId: string): Observable<void> {
    return this.http.delete<void>(
      this.url(`/${encodeURIComponent(groupId)}/members/${encodeURIComponent(userId)}`),
    );
  }
}
