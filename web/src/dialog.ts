// Questions asked in modal dialogs.

/** The parts of a <dialog> element that answered uses. */
export interface ModalDialog {
  addEventListener(type: string, listener: (e: Event) => void): void;
  removeEventListener(type: string, listener: (e: Event) => void): void;
  showModal(): void;
  close(): void;
}

/**
 * Opens a modal dialog and resolves with the first answer its controls
 * give: connect adds their listeners, calls done with the answer, and
 * returns a function that removes them. Escape (the cancel event)
 * answers onCancel. The answer is taken when the control is used, not
 * from the dialog's close event: that event arrives in a later task and
 * would otherwise answer a question asked after it.
 */
export function answered<T>(d: ModalDialog, connect: (done: (answer: T) => void) => () => void, onCancel: T): Promise<T> {
  return new Promise((resolve) => {
    let settled = false;
    let disconnect = () => {};
    const done = (answer: T) => {
      if (settled) return;
      settled = true;
      disconnect();
      d.removeEventListener("cancel", cancel);
      d.close();
      resolve(answer);
    };
    const cancel = (e: Event) => {
      e.preventDefault();
      done(onCancel);
    };
    disconnect = connect(done);
    d.addEventListener("cancel", cancel);
    d.showModal();
  });
}
