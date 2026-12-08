import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { GroupsService } from './groups.service';
import { ConfigService } from '../config.service';

const GW = 'http://gw.test';

describe('GroupsService (T-36.5)', () => {
  let http: HttpTestingController;
  let s: GroupsService;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    TestBed.inject(ConfigService).setForTest({ gatewayUrl: GW });
    http = TestBed.inject(HttpTestingController);
    s = TestBed.inject(GroupsService);
  });

  afterEach(() => http.verify());

  it('list vraca grupe, a za null praznu listu', () => {
    let got: unknown;
    s.list().subscribe((g) => (got = g));
    http.expectOne({ method: 'GET', url: `${GW}/api/groups` }).flush({ groups: null });
    expect(got).toEqual([]);
  });

  it('create salje samo naziv, bez ID-ja korisnika', () => {
    s.create('Tim').subscribe();
    const req = http.expectOne({ method: 'POST', url: `${GW}/api/groups` });
    expect(req.request.body).toEqual({ name: 'Tim' });
    req.flush({
      id: 'g1',
      name: 'Tim',
      ownerId: 'u1',
      createdAt: '',
      memberCount: 0,
      role: 'OWNER',
    });
  });

  it('get kodira ID u putanji i dopunjuje praznu listu clanova', () => {
    let members: unknown;
    s.get('a/b').subscribe((g) => (members = g.members));
    http
      .expectOne({ method: 'GET', url: `${GW}/api/groups/a%2Fb` })
      .flush({ id: 'a/b', members: null });
    expect(members).toEqual([]);
  });

  it('addMember salje mejl u telu i vraca userId', () => {
    let id = '';
    s.addMember('g1', 'marko@example.com').subscribe((v) => (id = v));
    const req = http.expectOne({ method: 'POST', url: `${GW}/api/groups/g1/members` });
    expect(req.request.body).toEqual({ email: 'marko@example.com' });
    expect(req.request.urlWithParams).not.toContain('marko');
    req.flush({ userId: 'u2' });
    expect(id).toBe('u2');
  });

  it('removeMember zove DELETE za clana', () => {
    s.removeMember('g1', 'u2').subscribe();
    http
      .expectOne({ method: 'DELETE', url: `${GW}/api/groups/g1/members/u2` })
      .flush(null, { status: 204, statusText: 'No Content' });
  });
});
