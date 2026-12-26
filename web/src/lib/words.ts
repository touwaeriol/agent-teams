import type { ServerText } from "@/i18n";
import { serverText } from "@/i18n";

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
