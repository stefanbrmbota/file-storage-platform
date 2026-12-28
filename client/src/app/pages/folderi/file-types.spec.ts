import {
  ACCEPT_ATTR,
  ALLOWED_EXTENSIONS,
  extensionOf,
  previewKind,
  validateFileType,
  validateNewVersionType,
} from './file-types';

describe('file-types (US-65)', () => {
  it('prihvata samo ekstenzije sa whitelist-e', () => {
    expect(validateFileType('cv.pdf')).toBeNull();
    expect(validateFileType('SLIKA.PNG')).toBeNull();
    expect(validateFileType('skripta.exe')).not.toBeNull();
    expect(validateFileType('stranica.html')).not.toBeNull();
    expect(validateFileType('crtez.svg')).not.toBeNull();
    expect(validateFileType('README')).not.toBeNull();
    expect(validateFileType('.pdf')).not.toBeNull();
  });

  it('nova verzija mora imati istu ekstenziju', () => {
    expect(validateNewVersionType('cv.pdf', 'cv-v2.PDF')).toBeNull();
    expect(validateNewVersionType('cv.pdf', 'cv.docx')).not.toBeNull();
    expect(validateNewVersionType('cv.pdf', 'cv.exe')).not.toBeNull();
  });

  it('čita ekstenziju i pravi accept atribut', () => {
    expect(extensionOf('a.tar.zip')).toBe('zip');
    expect(extensionOf('bez')).toBe('');
    expect(ACCEPT_ATTR).toContain('.pdf');
    expect(ACCEPT_ATTR).not.toContain('.html');
  });

  it('određuje vrstu pregleda za svaku dozvoljenu ekstenziju (US-26)', () => {
    const kinds = Object.fromEntries(ALLOWED_EXTENSIONS.map((e) => [e, previewKind('datoteka.' + e)]));
    expect(kinds).toEqual({
      txt: 'text', csv: 'text', md: 'text', json: 'text',
      png: 'image', jpg: 'image', jpeg: 'image', gif: 'image', webp: 'image',
      pdf: null, zip: null, docx: null, xlsx: null, pptx: null, mp3: null, mp4: null,
    });
  });

  it('nema pregleda za nedozvoljen tip i naziv bez ekstenzije (US-26)', () => {
    expect(previewKind('SLIKA.PNG')).toBe('image');
    expect(previewKind('stranica.html')).toBeNull();
    expect(previewKind('crtez.svg')).toBeNull();
    expect(previewKind('README')).toBeNull();
    expect(previewKind('a.constructor')).toBeNull();
  });
});
