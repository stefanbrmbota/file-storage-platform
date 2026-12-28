import { Component, DestroyRef, ElementRef, OnInit, afterNextRender, inject, input, output, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { HttpErrorResponse } from '@angular/common/http';
import { apiErrorMessage } from '../../../core/http/api-error';
import { FilesApi, formatSize } from '../files-api';
import { PreviewKind, previewKind } from '../file-types';

/** Datoteka koja se pregleda. */
export interface PreviewFile {
  id: string;
  name: string;
  size: number;
}

/** Veće datoteke se ne prikazuju, da pregledač ne bi zakočio. */
export const MAX_PREVIEW_BYTES: Record<PreviewKind, number> = {
  text: 1024 * 1024,
  image: 10 * 1024 * 1024,
};

/**
 * Dijalog za pregled tekstualne datoteke ili slike (US-26, T-26.2). Tekst se
 * prikazuje samo interpolacijom (nikad innerHTML), pa se HTML iz datoteke ne
 * izvršava. Slika se prikazuje preko object URL-a koji se oslobađa pri
 * zatvaranju. Pravo pristupa proverava Files servis.
 */
@Component({
  selector: 'app-preview-dialog',
  templateUrl: './preview-dialog.html',
  styleUrl: './preview-dialog.css',
  host: { '(document:keydown.escape)': 'close()' },
})
export class PreviewDialog implements OnInit {
  private readonly api = inject(FilesApi);
  private readonly destroyRef = inject(DestroyRef);
  private readonly host: ElementRef<HTMLElement> = inject(ElementRef);

  readonly file = input.required<PreviewFile>();
  readonly closed = output<void>();

  protected readonly loading = signal(true);
  protected readonly error = signal<string | null>(null);
  protected readonly text = signal<string | null>(null);
  protected readonly imageUrl = signal<string | null>(null);

  constructor() {
    afterNextRender(() => this.host.nativeElement.querySelector<HTMLButtonElement>('button.close')?.focus());
    this.destroyRef.onDestroy(() => this.releaseImage());
  }

  ngOnInit(): void {
    const { id, name, size } = this.file();
    const kind = previewKind(name);
    if (!kind) {
      this.fail('Pregled nije moguć za ovaj tip datoteke. Preuzmi je da bi je otvorio.');
      return;
    }
    if (size > MAX_PREVIEW_BYTES[kind]) {
      this.fail(`Datoteka je prevelika za pregled (najviše ${formatSize(MAX_PREVIEW_BYTES[kind])}). Preuzmi je da bi je otvorio.`);
      return;
    }
    this.api
      .content(id)
      // Posle zatvaranja odgovor se odbacuje, pa ne nastaje object URL koji niko ne oslobađa.
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: (blob) => void this.show(kind, blob),
        error: (err) => void this.showError(err),
      });
  }

  private async show(kind: PreviewKind, blob: Blob): Promise<void> {
    if (kind === 'image') {
      this.imageUrl.set(URL.createObjectURL(blob));
    } else {
      this.text.set(await blob.text());
    }
    this.loading.set(false);
  }

  /** Uz responseType "blob" i telo greške stiže kao Blob, pa se prvo pročita. */
  private async showError(err: unknown): Promise<void> {
    if (err instanceof HttpErrorResponse && err.error instanceof Blob) {
      let body: unknown = null;
      try {
        body = JSON.parse(await err.error.text());
      } catch {
        // telo nije JSON: ostaje opšta poruka za status
      }
      err = new HttpErrorResponse({ status: err.status, error: body });
    }
    this.fail(apiErrorMessage(err));
  }

  protected imageFailed(): void {
    this.releaseImage();
    this.fail('Sliku nije moguće prikazati.');
  }

  private fail(message: string): void {
    this.error.set(message);
    this.loading.set(false);
  }

  private releaseImage(): void {
    const url = this.imageUrl();
    if (url) {
      URL.revokeObjectURL(url);
      this.imageUrl.set(null);
    }
  }

  protected close(): void {
    this.closed.emit();
  }
}
