// #175 wording: 讨论串 is called 任务 in the interface, and a thread's 主任务 / 主要任务 are its 步骤. The keys (the source
// text) and the server's texts keep the old words; every shown text goes through here once.
const WORDS: [RegExp, string][] = [
  [/讨论串的组长拆任务时/g, "组长拆分工作时"], // two different 任务 in one clause
  [/讨论串/g, "任务"],
  [/主要任务|主任务/g, "步骤"],
  [/^待验收$|(?<=· )待验收$/g, "等你验收"], // one name for the state everywhere
  [/^待验收提醒$/g, "验收提醒"],
];

export const newWords = (text: string): string => WORDS.reduce((s, [from, to]) => s.replace(from, to), text);
