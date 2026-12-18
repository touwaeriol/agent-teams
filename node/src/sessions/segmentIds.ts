/** Names a turn's text segments `<turn_id>:<n>`, unique in the session as turn ids are. */
export class SegmentIds {
  private turn = "t_";
  private n = 0;
  private readonly byKey = new Map<string, string>();

  begin(turnId: string): void {
    this.turn = turnId;
    this.n = 0;
    this.byKey.clear();
  }

  next(): string {
    return `${this.turn}:${this.n++}`;
  }

  /** The segment of a runtime item (Codex agentMessage id), named when first seen in the turn. */
  of(key: string): string {
    const id = this.byKey.get(key) ?? this.next();
    this.byKey.set(key, id);
    return id;
  }
}
