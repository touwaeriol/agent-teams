// The one-time 开启通知 card on the home page of the user's first project (components/app/EnablePush.vue), per user on
// this device: waiting to be answered, or answered for good.
import { readLocal, writeLocal } from "./persist";

const key = (user: string) => `push-prompt:${user}`;

export const pushPromptWaits = (user: string): boolean => readLocal(key(user)) === "ask";

/** The user has just created their first project. */
export function askForPush(user: string): void {
  if (!readLocal(key(user))) writeLocal(key(user), "ask");
}

export const pushPromptAnswered = (user: string): void => writeLocal(key(user), "done");
