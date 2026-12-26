// Toasts: Element Plus messages with the sonner API the React app used (toast(), .success,
// .error, .info). Top-centre, closable, themed in styles/element.css. An optional action puts a
// button (撤销 …) after the text; clicking it closes the toast and runs the action.
import { h } from "vue";
import { ElMessage, type MessageHandler, type MessageOptions } from "element-plus/es/components/message/index.mjs";

type Kind = "success" | "error" | "info" | "warning";

/** A button on the toast, e.g. 撤销. */
export interface ToastAction {
  label: string;
  onClick: () => void;
}

const DURATION = 4000;
/** Undo window for action toasts (5 s). */
export const ACTION_DURATION = 5000;

function content(message: string, actions: ToastAction[], close: () => void) {
  const click = (action: ToastAction) => () => {
    close();
    action.onClick();
  };
  return h("span", { class: "inline-flex items-center gap-3" }, [
    h("span", message),
    ...actions.map((a) => h("button", { type: "button", class: "font-medium text-primary underline-offset-2 hover:underline", "data-toast-action": "", onClick: click(a) }, a.label)),
  ]);
}

function show(type: Kind | undefined, message: string, action?: ToastAction | ToastAction[]): void {
  const options: MessageOptions = { message, type: type ?? "info", showClose: true, duration: DURATION, grouping: true, plain: true };
  const actions = action ? [action].flat() : [];
  if (!actions.length) return void ElMessage(options);
  const handle: MessageHandler = ElMessage({ ...options, message: content(message, actions, () => handle.close()), duration: ACTION_DURATION, grouping: false });
}

export const toast = Object.assign((message: string, action?: ToastAction) => show(undefined, message, action), {
  success: (message: string, action?: ToastAction | ToastAction[]) => show("success", message, action),
  error: (message: string) => show("error", message),
  info: (message: string, action?: ToastAction | ToastAction[]) => show("info", message, action),
  warning: (message: string) => show("warning", message),
});
