import { TestBed, ComponentFixture } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { Grupe } from './grupe';
import { ConfigService } from '../../core/config.service';

const GW = 'http://gw.test';
const group = (id: string, name: string, role: 'OWNER' | 'MEMBER', memberCount = 0) => ({
  id,
  name,
  ownerId: role === 'OWNER' ? 'ana' : 'marko',
  createdAt: '2026-12-08T10:00:00Z',
  memberCount,
  role,
});

describe('Grupe (T-36.5)', () => {
  let http: HttpTestingController;
  let fixture: ComponentFixture<Grupe>;
  let el: HTMLElement;

  const render = () => {
    fixture.detectChanges();
    return el;
  };
  const type = (selector: string, value: string) => {
    const input = el.querySelector<HTMLInputElement>(selector)!;
    input.value = value;
    input.dispatchEvent(new Event('input'));
  };
  const submit = (selector: string) => {
    el.querySelector<HTMLFormElement>(selector)!.dispatchEvent(new Event('submit'));
    render();
  };
  const buttons = (selector: string) =>
    Array.from(el.querySelectorAll<HTMLButtonElement>(selector));

  /** Ucitava stranicu sa datim grupama. */
  const open = (groups: unknown[]) => {
    fixture = TestBed.createComponent(Grupe);
    el = fixture.nativeElement as HTMLElement;
    render();
    http.expectOne(`${GW}/api/groups`).flush({ groups });
    render();
  };

  beforeEach(() => {
    TestBed.configureTestingModule({
      imports: [Grupe],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    TestBed.inject(ConfigService).setForTest({ gatewayUrl: GW });
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('prikazuje moje grupe sa ulogom i brojem clanova', () => {
    open([group('g1', 'Tim', 'OWNER', 2), group('g2', 'Markova', 'MEMBER', 1)]);
    const items = buttons('.group').map((b) =>
      Array.from(b.querySelectorAll('span')).map((s) => s.textContent!.trim()),
    );
    expect(items).toEqual([
      ['Tim', 'vlasnik', '2 člana'],
      ['Markova', 'član', '1 član'],
    ]);
  });

  it('broj clanova je u pravilnoj mnozini', () => {
    open([0, 1, 2, 5, 11, 12, 21, 22, 25].map((n) => group('g' + n, 'G', 'OWNER', n)));
    expect(
      Array.from(el.querySelectorAll('.group__count')).map((s) => s.textContent!.trim()),
    ).toEqual([
      '0 članova',
      '1 član',
      '2 člana',
      '5 članova',
      '11 članova',
      '12 članova',
      '21 član',
      '22 člana',
      '25 članova',
    ]);
  });

  it('bez grupa prikazuje poruku', () => {
    open([]);
    expect(el.querySelector('.empty')?.textContent).toContain('Nemaš nijednu grupu');
  });

  it('greska pri ucitavanju liste se prikazuje na stranici', () => {
    fixture = TestBed.createComponent(Grupe);
    el = fixture.nativeElement as HTMLElement;
    render();
    http
      .expectOne(`${GW}/api/groups`)
      .flush({ error: 'servis trenutno nije dostupan' }, { status: 503, statusText: 'x' });
    render();
    expect(el.querySelector('[role=alert]')?.textContent).toContain(
      'servis trenutno nije dostupan',
    );
  });

  it('pravi grupu, dodaje je na vrh i otvara je', () => {
    open([group('g1', 'Stara', 'OWNER')]);
    type('#group-name', '  Nova  ');
    submit('.create-form');
    const req = http.expectOne({ method: 'POST', url: `${GW}/api/groups` });
    expect(req.request.body).toEqual({ name: 'Nova' });
    req.flush(group('g2', 'Nova', 'OWNER'));
    render();
    http.expectOne(`${GW}/api/groups/g2`).flush({ ...group('g2', 'Nova', 'OWNER'), members: [] });
    render();

    expect(buttons('.group')[0].textContent).toContain('Nova');
    expect(el.querySelector('h2:not(#moje-grupe)')?.textContent).toContain('Nova');
    expect(el.querySelector('.empty')?.textContent).toContain('Grupa još nema članova');
  });

  it('prazan naziv se ne salje serveru', () => {
    open([]);
    type('#group-name', '   ');
    submit('.create-form');
    expect(el.querySelector('[role=alert]')?.textContent).toContain('od 1 do 100 znakova');
  });

  it('vlasnik dodaje clana po mejlu i vidi ga u listi', () => {
    open([group('g1', 'Tim', 'OWNER')]);
    buttons('.group')[0].click();
    render();
    http.expectOne(`${GW}/api/groups/g1`).flush({ ...group('g1', 'Tim', 'OWNER'), members: [] });
    render();

    type('#member-email', 'marko@example.com');
    submit('.member-form');
    const req = http.expectOne({ method: 'POST', url: `${GW}/api/groups/g1/members` });
    expect(req.request.body).toEqual({ email: 'marko@example.com' });
    req.flush({ userId: 'u2' });
    render();
    http
      .expectOne(`${GW}/api/groups/g1`)
      .flush({
        ...group('g1', 'Tim', 'OWNER'),
        members: [{ userId: 'u2', email: 'marko@example.com', addedAt: '2026-12-08T11:00:00Z' }],
      });
    render();

    expect(el.querySelector('.member__name')?.textContent).toContain('marko@example.com');
    expect(el.querySelector('[role=status]')?.textContent).toContain(
      'marko@example.com je u grupi',
    );
    expect(buttons('.group')[0].textContent).toContain('1 član');
  });

  it('nepoznat mejl prikazuje jasnu gresku', () => {
    open([group('g1', 'Tim', 'OWNER')]);
    buttons('.group')[0].click();
    render();
    http.expectOne(`${GW}/api/groups/g1`).flush({ ...group('g1', 'Tim', 'OWNER'), members: [] });
    render();

    type('#member-email', 'niko@example.com');
    submit('.member-form');
    http
      .expectOne(`${GW}/api/groups/g1/members`)
      .flush({ error: 'korisnik nije pronadjen' }, { status: 404, statusText: 'Not Found' });
    render();
    expect(el.querySelector('[role=alert]')?.textContent).toContain(
      'Ne postoji aktivan nalog sa tim mejlom',
    );
  });

  it('neispravan mejl se ne salje serveru', () => {
    open([group('g1', 'Tim', 'OWNER')]);
    buttons('.group')[0].click();
    render();
    http.expectOne(`${GW}/api/groups/g1`).flush({ ...group('g1', 'Tim', 'OWNER'), members: [] });
    render();
    type('#member-email', 'nije-mejl');
    submit('.member-form');
    expect(el.querySelector('[role=alert]')?.textContent).toContain('Unesi ispravan mejl');
  });

  it('vlasnik uklanja clana', () => {
    const marko = { userId: 'u2', email: 'marko@example.com', addedAt: '2026-12-08T11:00:00Z' };
    open([group('g1', 'Tim', 'OWNER', 1)]);
    buttons('.group')[0].click();
    render();
    http
      .expectOne(`${GW}/api/groups/g1`)
      .flush({ ...group('g1', 'Tim', 'OWNER', 1), members: [marko] });
    render();

    buttons('.danger')[0].click();
    render();
    http
      .expectOne({ method: 'DELETE', url: `${GW}/api/groups/g1/members/u2` })
      .flush(null, { status: 204, statusText: 'No Content' });
    render();
    http.expectOne(`${GW}/api/groups/g1`).flush({ ...group('g1', 'Tim', 'OWNER'), members: [] });
    render();

    expect(el.querySelector('.member')).toBeNull();
    expect(el.querySelector('[role=status]')?.textContent).toContain(
      'marko@example.com više nije u grupi',
    );
    expect(buttons('.group')[0].textContent).toContain('0 članova');
  });

  it('clan vidi grupu bez forme za dodavanje i bez dugmadi za uklanjanje', () => {
    open([group('g2', 'Markova', 'MEMBER', 2)]);
    buttons('.group')[0].click();
    render();
    http.expectOne(`${GW}/api/groups/g2`).flush({
      ...group('g2', 'Markova', 'MEMBER', 2),
      members: [
        { userId: 'ana', addedAt: '2026-12-08T11:00:00Z' },
        { userId: 'jelena', addedAt: '2026-12-08T11:00:00Z' },
      ],
    });
    render();

    expect(el.querySelector('#member-email')).toBeNull();
    expect(el.querySelector('.danger')).toBeNull();
    expect(el.querySelector('.note')?.textContent).toContain('Član si ove grupe');
    expect(el.textContent).toContain('Broj članova: 2');
  });

  it('grupa koja vise ne postoji prikazuje gresku i osvezava listu', () => {
    open([group('g1', 'Tim', 'OWNER')]);
    buttons('.group')[0].click();
    render();
    http
      .expectOne(`${GW}/api/groups/g1`)
      .flush({ error: 'grupa nije pronadjena' }, { status: 404, statusText: 'Not Found' });
    render();
    expect(el.querySelector('[role=alert]')?.textContent).toContain('grupa nije pronadjena');
    http.expectOne(`${GW}/api/groups`).flush({ groups: [] });
  });

  it('naziv grupe se prikazuje kao tekst, ne kao HTML', () => {
    open([group('g1', '<img src=x onerror=alert(1)>', 'OWNER')]);
    expect(el.querySelector('.group img')).toBeNull();
    expect(el.querySelector('.group__name')?.textContent).toBe('<img src=x onerror=alert(1)>');
  });
});
