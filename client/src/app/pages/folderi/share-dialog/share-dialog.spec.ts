import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ShareDialog, ShareResource } from './share-dialog';
import { ConfigService } from '../../../core/config.service';
import { Share } from '../../../core/shares/shares.service';
import { Group } from '../../../core/groups/groups.service';

const GW = 'http://gw.test/api';
const FOLDER: ShareResource = { id: 'f1', name: 'Fakultet', type: 'FOLDER' };

function share(over: Partial<Share>): Share {
  return {
    resourceId: 'f1', granteeType: 'USER', granteeId: 'u2', permission: 'READ',
    grantedBy: 'u1', grantedAt: '2026-12-09T10:00:00Z', ...over,
  };
}

const GROUPS: Group[] = [
  { id: 'g1', name: 'Tim', ownerId: 'u1', createdAt: '', memberCount: 2, role: 'OWNER' },
  { id: 'g2', name: 'Tudja', ownerId: 'u9', createdAt: '', memberCount: 3, role: 'MEMBER' },
];

describe('ShareDialog (T-37.5)', () => {
  let http: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      imports: [ShareDialog],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    TestBed.inject(ConfigService).setForTest({ gatewayUrl: 'http://gw.test' });
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  async function open(shares: Share[] = [], resource = FOLDER) {
    const fixture = TestBed.createComponent(ShareDialog);
    fixture.componentRef.setInput('resource', resource);
    fixture.detectChanges();
    http.expectOne(`${GW}/shares/${resource.id}`).flush({ shares });
    http.expectOne(`${GW}/groups`).flush({ groups: GROUPS });
    await fixture.whenStable();
    fixture.detectChanges();
    const el = fixture.nativeElement as HTMLElement;
    return { fixture, el };
  }

  function type(el: HTMLElement, selector: string, value: string) {
    const input = el.querySelector<HTMLInputElement | HTMLSelectElement>(selector)!;
    input.value = value;
    input.dispatchEvent(new Event(input instanceof HTMLSelectElement ? 'change' : 'input'));
  }

  function submit(el: HTMLElement) {
    el.querySelector<HTMLFormElement>('form.share-form')!.dispatchEvent(new Event('submit'));
  }

  it('prikazuje s kim je podeljeno: mejl, grupu i nasledjeno', async () => {
    const { el } = await open([
      share({ email: 'marko@example.com', permission: 'WRITE' }),
      share({ granteeType: 'GROUP', granteeId: 'g1', groupName: 'Tim' }),
      share({ granteeId: 'u3', email: 'jelena@example.com', viaResourceId: 'parent' }),
    ]);
    const items = Array.from(el.querySelectorAll('.shares li')).map((li) => li.textContent?.replace(/\s+/g, ' ').trim());
    expect(items[0]).toContain('marko@example.com');
    expect(items[0]).toContain('čitanje i izmena');
    expect(items[1]).toContain('grupa Tim');
    expect(items[2]).toContain('nasleđeno sa foldera iznad');
    // Nasledjeno se ukida na folderu iznad, ne ovde.
    expect(el.querySelectorAll('.shares li')[2].querySelector('button')).toBeNull();
    expect(el.querySelector('h2')?.textContent).toContain('Podeli folder „Fakultet“');
  });

  it('prazna lista i napomena za folder', async () => {
    const { el } = await open();
    expect(el.textContent).toContain('Još nije podeljeno ni sa kim.');
    expect(el.textContent).toContain('važi i za sve što je u njemu');
  });

  it('deli korisniku po mejlu sa izabranim pravom i osvezava listu', async () => {
    const { fixture, el } = await open();
    type(el, '#share-email', ' marko@example.com ');
    type(el, '#share-permission', 'WRITE');
    fixture.detectChanges(); // u aplikaciji Angular sam osvezava prikaz posle kucanja
    submit(el);
    const req = http.expectOne({ method: 'POST', url: `${GW}/shares` });
    expect(req.request.body).toEqual({ resourceId: 'f1', email: 'marko@example.com', permission: 'WRITE' });
    req.flush(share({ email: 'marko@example.com', permission: 'WRITE' }), { status: 201, statusText: 'Created' });
    http.expectOne(`${GW}/shares/f1`).flush({ shares: [share({ email: 'marko@example.com', permission: 'WRITE' })] });
    fixture.detectChanges();
    expect(el.querySelector('[role=status]')?.textContent).toContain('Podeljeno sa marko@example.com');
    expect(el.querySelector('.shares')?.textContent).toContain('marko@example.com');
    expect(el.querySelector<HTMLInputElement>('#share-email')!.value).toBe('');
  });

  it('ne salje neispravan mejl', async () => {
    const { fixture, el } = await open();
    type(el, '#share-email', 'nije-mejl');
    submit(el);
    fixture.detectChanges();
    http.expectNone(`${GW}/shares`);
    expect(el.querySelector('[role=alert]')?.textContent).toContain('ispravan mejl');
  });

  it('deli grupi; nudi samo grupe koje korisnik poseduje', async () => {
    const { fixture, el } = await open();
    el.querySelectorAll<HTMLInputElement>('input[type=radio]')[1].dispatchEvent(new Event('change'));
    fixture.detectChanges();
    const options = Array.from(el.querySelectorAll('#share-group option')).map((o) => o.textContent);
    expect(options).toEqual(['Izaberi grupu…', 'Tim']);

    submit(el);
    fixture.detectChanges();
    expect(el.querySelector('[role=alert]')?.textContent).toContain('Izaberi grupu');

    type(el, '#share-group', 'g1');
    submit(el);
    const req = http.expectOne({ method: 'POST', url: `${GW}/shares` });
    expect(req.request.body).toEqual({ resourceId: 'f1', groupId: 'g1', permission: 'READ' });
    req.flush(share({ granteeType: 'GROUP', granteeId: 'g1', groupName: 'Tim' }));
    http.expectOne(`${GW}/shares/f1`).flush({ shares: [] });
    fixture.detectChanges();
    expect(el.querySelector('[role=status]')?.textContent).toContain('grupom Tim');
  });

  it('prikazuje gresku servera (npr. korisnik ne postoji)', async () => {
    const { fixture, el } = await open();
    type(el, '#share-email', 'nema@example.com');
    submit(el);
    http.expectOne(`${GW}/shares`).flush({ error: 'korisnik nije pronadjen' }, { status: 404, statusText: 'Not Found' });
    fixture.detectChanges();
    expect(el.querySelector('[role=alert]')?.textContent?.trim()).toBeTruthy();
  });

  it('ukida deljenje korisniku i grupi', async () => {
    const { fixture, el } = await open([
      share({ email: 'marko@example.com' }),
      share({ granteeType: 'GROUP', granteeId: 'g1', groupName: 'Tim' }),
    ]);
    el.querySelectorAll<HTMLButtonElement>('.shares button')[1].click();
    http.expectOne({ method: 'DELETE', url: `${GW}/shares/f1/groups/g1` }).flush(null);
    http.expectOne(`${GW}/shares/f1`).flush({ shares: [share({ email: 'marko@example.com' })] });
    fixture.detectChanges();
    expect(el.querySelector('[role=status]')?.textContent).toContain('grupa Tim je ukinuto');

    el.querySelector<HTMLButtonElement>('.shares button')!.click();
    http.expectOne({ method: 'DELETE', url: `${GW}/shares/f1/users/u2` }).flush(null);
    http.expectOne(`${GW}/shares/f1`).flush({ shares: [] });
  });

  it('zatvara se na dugme, pozadinu i Escape', async () => {
    const { fixture, el } = await open();
    let closed = 0;
    fixture.componentInstance.closed.subscribe(() => closed++);
    el.querySelector<HTMLButtonElement>('.close')!.click();
    el.querySelector<HTMLElement>('.backdrop')!.click();
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    expect(closed).toBe(3);
  });

  it('naziv resursa se prikazuje kao tekst, ne kao HTML', async () => {
    const { el } = await open([], { id: 'd1', name: '<img src=x onerror=alert(1)>', type: 'FILE' });
    expect(el.querySelector('h2 img')).toBeNull();
    expect(el.querySelector('h2')?.textContent).toContain('Podeli datoteku „<img src=x onerror=alert(1)>“');
  });
});
