import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { MAX_PREVIEW_BYTES, PreviewDialog, PreviewFile } from './preview-dialog';
import { ConfigService } from '../../../core/config.service';

const URL_D1 = 'http://gw.test/api/files/d1/content';

describe('PreviewDialog (US-26)', () => {
  let http: HttpTestingController;
  const create = vi.fn(() => 'blob:http://gw.test/slika');
  const revoke = vi.fn();
  const original = { create: URL.createObjectURL, revoke: URL.revokeObjectURL };

  beforeEach(() => {
    create.mockClear();
    revoke.mockClear();
    URL.createObjectURL = create;
    URL.revokeObjectURL = revoke;
    TestBed.configureTestingModule({
      imports: [PreviewDialog],
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    TestBed.inject(ConfigService).setForTest({ gatewayUrl: 'http://gw.test' });
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    http.verify();
    URL.createObjectURL = original.create;
    URL.revokeObjectURL = original.revoke;
  });

  function open(file: Partial<PreviewFile> = {}) {
    const fixture = TestBed.createComponent(PreviewDialog);
    fixture.componentRef.setInput('file', { id: 'd1', name: 'beleska.txt', size: 10, ...file });
    fixture.detectChanges();
    return fixture;
  }

  const el = (f: ReturnType<typeof open>) => f.nativeElement as HTMLElement;

  /** Čeka da se Blob pročita i da se prikaz osveži. */
  async function settle(f: ReturnType<typeof open>, selector: string) {
    await vi.waitFor(() => {
      f.detectChanges();
      expect(el(f).querySelector(selector)).not.toBeNull();
    });
  }

  it('prikazuje tekst, a HTML iz datoteke ostaje običan tekst', async () => {
    const f = open();
    const payload = '<img src=x onerror="alert(1)"><script>alert(2)</script>';
    http.expectOne(URL_D1).flush(new Blob([payload]));
    await settle(f, 'pre');

    expect(el(f).querySelector('pre')!.textContent).toBe(payload);
    expect(el(f).querySelector('pre')!.children.length).toBe(0);
    expect(el(f).querySelector('img')).toBeNull();
  });

  it('javlja da je datoteka prazna', async () => {
    const f = open({ size: 0 });
    http.expectOne(URL_D1).flush(new Blob([]));
    await vi.waitFor(() => {
      f.detectChanges();
      expect(el(f).textContent).toContain('Datoteka je prazna');
    });
  });

  it('prikazuje sliku preko object URL-a i oslobađa ga pri zatvaranju', async () => {
    const f = open({ name: 'slika.png' });
    http.expectOne(URL_D1).flush(new Blob(['png'], { type: 'image/png' }));
    await settle(f, 'img');

    expect(el(f).querySelector('img')!.getAttribute('src')).toBe('blob:http://gw.test/slika');
    f.destroy();
    expect(revoke).toHaveBeenCalledWith('blob:http://gw.test/slika');
  });

  it('ne traži sadržaj prevelike datoteke', () => {
    const f = open({ size: MAX_PREVIEW_BYTES.text + 1 });
    http.expectNone(URL_D1);
    expect(el(f).textContent).toContain('prevelika za pregled');
  });

  it('ne traži sadržaj tipa koji nema pregled', () => {
    const f = open({ name: 'cv.pdf' });
    http.expectNone(URL_D1);
    expect(el(f).textContent).toContain('Pregled nije moguć');
  });

  it('prikazuje poruku servisa i kad greška stigne kao Blob', async () => {
    const f = open();
    http
      .expectOne(URL_D1)
      .flush(new Blob(['{"error":"file not found"}']), { status: 404, statusText: 'Not Found' });
    await settle(f, '.error');

    expect(el(f).querySelector('.error')!.textContent).toContain('file not found');
  });

  it('daje opštu poruku kad telo greške nije JSON', async () => {
    const f = open();
    http.expectOne(URL_D1).flush(new Blob(['<html>']), { status: 502, statusText: 'Bad Gateway' });
    await settle(f, '.error');

    expect(el(f).querySelector('.error')!.textContent).toContain('Server');
  });

  it('posle zatvaranja odbacuje zahtev koji je još u toku', () => {
    const f = open({ name: 'slika.png' });
    const req = http.expectOne(URL_D1);
    f.destroy();

    expect(req.cancelled).toBe(true);
    expect(create).not.toHaveBeenCalled();
  });

  it('zatvara se na Escape i na dugme', () => {
    const f = open({ name: 'cv.pdf' });
    const closed = vi.fn();
    f.componentInstance.closed.subscribe(closed);
    el(f).querySelector<HTMLButtonElement>('button.close')!.click();
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));

    expect(closed).toHaveBeenCalledTimes(2);
  });
});
