// Requête annulable dont seule la dernière réponse est appliquée.
// cancel() invalide le jeton en cours : une réponse tardive (après fermeture,
// masquage ou fin de session) est alors ignorée par current().

export interface LatestTicket {
  readonly signal: AbortSignal;
  current(): boolean;
}

export class LatestRequest {
  private controller: AbortController | null = null;
  private generation = 0;

  /** Annule la requête précédente et en démarre une nouvelle, bornée par timeoutMs. */
  begin(timeoutMs: number): LatestTicket {
    this.cancel();
    const controller = new AbortController();
    this.controller = controller;
    const generation = this.generation;
    return {
      signal: AbortSignal.any([controller.signal, AbortSignal.timeout(timeoutMs)]),
      current: () => generation === this.generation,
    };
  }

  /** Interrompt la requête en cours et invalide sa réponse. */
  cancel() {
    this.generation++;
    this.controller?.abort();
    this.controller = null;
  }

  /** Libère une requête terminée sans invalider son résultat. */
  finish(ticket: LatestTicket) {
    if (ticket.current()) this.controller = null;
  }
}
