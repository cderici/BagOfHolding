// The calls to Depot's HTTP API. Cookies carry the session; the browser
// adds the Origin header that the server checks on changing requests.

import { ApiError, parseError } from "./apierror";
import type { FormItem, Photo } from "./form";
import type { ValueCount } from "./keys";
import type { Patch } from "./values";
import { assertionJSON, attestationJSON, creationOptions, requestOptions } from "./webauthn";

/** An item as the item page and the form get it. */
export interface Item extends FormItem {
  created_at: string;
  created_by: string | null;
  updated_at: string;
}

/**
 * Throws a NotSupportedError when the browser has no passkey API (an old
 * browser, or a page outside a secure context), before any request.
 */
function passkeysSupported(): void {
  if (!globalThis.navigator?.credentials) throw new DOMException("this browser has no passkey support here", "NotSupportedError");
}

/** An item in a list. */
export interface Entry {
  id: number;
  number: number | null;
  excerpt: string;
  category: string | null;
  owners: string[];
  tags: string[];
  location: string | null;
  cover_photo: number | null;
  photo_count: number;
  updated_at: string;
  updated_by: string | null;
}

export interface ListReply {
  items: Entry[];
  /** The cursor of the next page when browsing; null at the end and for a search. */
  next: string | null;
  /** A search: more than 100 items match. */
  more: boolean;
}

export interface AllValues {
  owners: ValueCount[];
  categories: ValueCount[];
  tags: ValueCount[];
  locations: ValueCount[];
}

export interface PhotoReply {
  photo: Photo;
  version: number;
}

type Fetch = (path: string, init: RequestInit) => Promise<Response>;

export class Api {
  /** Called when an API request answers 401: the session is gone. Sign-in requests (/auth/…) don't call it. */
  onUnauthorized: () => void = () => {};

  constructor(private readonly fetchFn: Fetch) {}

  private failed(path: string, status: number, body: string): ApiError {
    if (status === 401 && !path.startsWith("/auth/")) this.onUnauthorized();
    return parseError(status, body);
  }

  private async call(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<Response> {
    const init: RequestInit = { method, credentials: "same-origin" };
    if (body !== undefined) {
      init.body = JSON.stringify(body);
      init.headers = { "Content-Type": "application/json" };
    }
    if (signal) init.signal = signal;
    const res = await this.fetchFn(path, init);
    if (res.ok) return res;
    throw this.failed(path, res.status, await res.text().catch(() => ""));
  }

  private async json<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
    return (await (await this.call(method, path, body, signal)).json()) as T;
  }

  me(): Promise<{ name: string; title: string }> {
    return this.json("GET", "/api/me");
  }

  list(path: string, signal: AbortSignal): Promise<ListReply> {
    return this.json("GET", path, undefined, signal);
  }

  item(id: number): Promise<Item> {
    return this.json("GET", `/api/items/${id}`);
  }

  create(body: Patch): Promise<Item> {
    return this.json("POST", "/api/items", body);
  }

  update(id: number, patch: Patch, version: number): Promise<Item> {
    return this.json("PATCH", `/api/items/${id}`, { ...patch, version });
  }

  async remove(id: number, version: number): Promise<void> {
    await this.call("DELETE", `/api/items/${id}?version=${version}`);
  }

  deletePhoto(id: number): Promise<{ version: number }> {
    return this.json("DELETE", `/api/photos/${id}`);
  }

  values(): Promise<AllValues> {
    return this.json("GET", "/api/values");
  }

  async nextNumber(): Promise<number | null> {
    return (await this.json<{ number: number | null }>("GET", "/api/next-number")).number;
  }

  enrollment(): Promise<{ link: string; expires_at: string }> {
    return this.json("POST", "/api/enrollments");
  }

  async logout(): Promise<void> {
    await this.call("POST", "/auth/logout");
  }

  /** Signs in with a passkey of this device. */
  async signIn(): Promise<void> {
    passkeysSupported();
    const opts = await this.json<{ publicKey: Record<string, unknown> }>("POST", "/auth/webauthn/login/begin");
    const cred = (await navigator.credentials.get(requestOptions(opts))) as PublicKeyCredential | null;
    if (!cred) throw Object.assign(new Error("no passkey"), { name: "NotAllowedError" });
    await this.call("POST", "/auth/webauthn/login/finish", assertionJSON(cred));
  }

  /** Creates a passkey with an enrollment token; the server then signs the device in. */
  async enroll(token: string, label: string): Promise<void> {
    passkeysSupported();
    const opts = await this.json<{ publicKey: Record<string, unknown> }>("POST", "/auth/webauthn/register/begin", { token, label });
    const cred = (await navigator.credentials.create(creationOptions(opts))) as PublicKeyCredential | null;
    if (!cred) throw Object.assign(new Error("no passkey"), { name: "NotAllowedError" });
    await this.call("POST", "/auth/webauthn/register/finish", attestationJSON(cred));
  }

  /**
   * Uploads one JPEG photo to an item, reporting the sent fraction. It
   * uses XMLHttpRequest, because fetch reports no upload progress.
   */
  uploadPhoto(itemId: number, jpeg: Blob, progress: (fraction: number) => void): Promise<PhotoReply> {
    const path = `/api/items/${itemId}/photos`;
    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open("POST", path);
      xhr.upload.onprogress = (e) => {
        if (e.lengthComputable && e.total > 0) progress(e.loaded / e.total);
      };
      xhr.onload = () => {
        if (xhr.status === 201) {
          try {
            resolve(JSON.parse(xhr.responseText) as PhotoReply);
          } catch (e) {
            reject(e);
          }
        } else reject(this.failed(path, xhr.status, xhr.responseText));
      };
      xhr.onerror = () => reject(new TypeError("the upload failed"));
      const form = new FormData();
      form.append("photo", jpeg, "photo.jpg");
      xhr.send(form);
    });
  }
}
