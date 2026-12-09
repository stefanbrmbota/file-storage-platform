import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { SharesService } from './shares.service';
import { ConfigService } from '../config.service';

const GW = 'http://gw.test';

describe('SharesService (T-37.5)', () => {
  let http: HttpTestingController;
  let s: SharesService;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    TestBed.inject(ConfigService).setForTest({ gatewayUrl: GW });
    http = TestBed.inject(HttpTestingController);
    s = TestBed.inject(SharesService);
  });

  afterEach(() => http.verify());

  it('list vraca deljenja resursa, a za null praznu listu', () => {
    let got: unknown;
    s.list('f/1').subscribe((x) => (got = x));
    http.expectOne({ method: 'GET', url: `${GW}/api/shares/f%2F1` }).flush({ shares: null });
    expect(got).toEqual([]);
  });

  it('share salje resurs, mejl ili grupu i pravo', () => {
    s.share('f1', { email: 'marko@example.com' }, 'READ').subscribe();
    let req = http.expectOne({ method: 'POST', url: `${GW}/api/shares` });
    expect(req.request.body).toEqual({ resourceId: 'f1', email: 'marko@example.com', permission: 'READ' });
    req.flush({});

    s.share('f1', { groupId: 'g1' }, 'WRITE').subscribe();
    req = http.expectOne({ method: 'POST', url: `${GW}/api/shares` });
    expect(req.request.body).toEqual({ resourceId: 'f1', groupId: 'g1', permission: 'WRITE' });
    req.flush({});
  });

  it('revoke ide na rutu za korisnika ili za grupu', () => {
    s.revoke('f1', 'USER', 'u2').subscribe();
    http.expectOne({ method: 'DELETE', url: `${GW}/api/shares/f1/users/u2` }).flush(null);
    s.revoke('f1', 'GROUP', 'g1').subscribe();
    http.expectOne({ method: 'DELETE', url: `${GW}/api/shares/f1/groups/g1` }).flush(null);
  });

  it('sharedWithMe vraca stavke, a za null praznu listu', () => {
    let got: unknown;
    s.sharedWithMe().subscribe((x) => (got = x));
    http.expectOne({ method: 'GET', url: `${GW}/api/shares/with-me` }).flush({ items: null });
    expect(got).toEqual([]);
  });
});
