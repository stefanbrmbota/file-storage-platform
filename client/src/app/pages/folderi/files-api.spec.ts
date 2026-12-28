import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { FilesApi } from './files-api';
import { ConfigService } from '../../core/config.service';

describe('FilesApi.content (US-26)', () => {
  let api: FilesApi;
  let http: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    TestBed.inject(ConfigService).setForTest({ gatewayUrl: 'http://gw.test' });
    api = TestBed.inject(FilesApi);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('traži sadržaj kroz gateway kao Blob', () => {
    let received: Blob | undefined;
    api.content('d1').subscribe((blob) => (received = blob));

    const req = http.expectOne('http://gw.test/api/files/d1/content');
    expect(req.request.method).toBe('GET');
    expect(req.request.responseType).toBe('blob');
    const body = new Blob(['zdravo'], { type: 'text/plain' });
    req.flush(body);

    expect(received).toBe(body);
  });

  it('enkoduje id u adresi', () => {
    api.content('../tudje?x=1').subscribe();
    http.expectOne('http://gw.test/api/files/..%2Ftudje%3Fx%3D1/content').flush(new Blob());
  });
});
