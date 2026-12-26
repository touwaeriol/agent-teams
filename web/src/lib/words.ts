import type { ServerText } from "@/i18n";
import { serverText } from "@/i18n";
import { markdownText } from "@/lib/markdown";

/** What the server gives a title and detail with: the *_text of what it words itself, in Chinese beside it for older clients. */
interface Worded {
  title: string;
  detail: string;
  title_text?: ServerText;
  detail_text?: ServerText;
}

/** The title in the user's language; somebody's own words, and an older record's, as they are. */
export const titleOf = (x: Pick<Worded, "title" | "title_text">): string => serverText(x.title_text, x.title);
export const detailOf = (x: Pick<Worded, "detail" | "detail_text">): string => serverText(x.detail_text, x.detail);

/** The same where somebody's own words may be Markdown (a lead's result, an observer's finding) but plain text is shown. */
export const plainTitleOf = (x: Pick<Worded, "title" | "title_text">): string => (x.title_text ? titleOf(x) : markdownText(x.title));
export const plainDetailOf = (x: Pick<Worded, "detail" | "detail_text">): string => (x.detail_text ? detailOf(x) : markdownText(x.detail));
