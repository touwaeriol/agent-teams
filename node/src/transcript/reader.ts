import type { SessionTranscript } from "../protocol.js";
import type { TranscriptEntry } from "./entries.js";

/** Reads one runtime's record of a conversation; throws (not found, unsupported, busy) with the reason. */
export type TranscriptReader = (b: SessionTranscript, absCwd: string) => Promise<TranscriptEntry[]>;
