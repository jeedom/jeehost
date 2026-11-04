// Transport shared by the session and authenticated operation clients.
// Session changes and retries stay in their respective callers.
export class HTTPError extends Error {
  readonly status: number;
  readonly code?: string;

  constructor(message: string, status: number, code?: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

export function errorMessage(error: unknown): string {
  if (error && typeof error === 'object' && 'message' in error) return String(error.message);
  return 'Requête impossible';
}

export async function fetchJSON<T>(path: string, options: RequestInit): Promise<T> {
  const response = await fetch(path, {cache: 'no-store', ...options});
  const body = await response.json();
  if (!response.ok) throw new HTTPError(body.error || 'Requête impossible', response.status, body.code);
  return body as T;
}
