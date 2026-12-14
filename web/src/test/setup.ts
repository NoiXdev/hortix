import '@testing-library/jest-dom/vitest';
import { toast } from '@noix-dev/brix-core';
import { afterEach } from 'vitest';

// Node's Request (what jsdom test runs use; jsdom ships no fetch) cannot
// resolve a relative URL, which openapi-fetch builds with baseUrl ''. A
// browser resolves it against the page; this does the same against the
// origin vitest.config.ts gives jsdom.
const NodeRequest = globalThis.Request;
class PageRequest extends NodeRequest {
  constructor(input: RequestInfo | URL, init?: RequestInit) {
    super(typeof input === 'string' && input.startsWith('/') ? new URL(input, window.location.origin) : input, init);
  }
}
globalThis.Request = PageRequest as typeof Request;

// jsdom does not implement scrolling; the router restores the scroll
// position on every navigation.
window.scrollTo = () => {};

// jsdom implements neither pointer capture nor scrollIntoView; Brix's
// select (Radix) calls both while it opens and highlights an option.
Element.prototype.hasPointerCapture ??= () => false;
Element.prototype.setPointerCapture ??= () => {};
Element.prototype.releasePointerCapture ??= () => {};
Element.prototype.scrollIntoView ??= () => {};

// jsdom has no ResizeObserver; Brix's tooltip (Radix) and snippet measure with it.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
};

// jsdom does not implement <dialog>'s modal API; ui/dialog.tsx uses the
// native element. showModal/close toggle `open` as a browser does, and
// close fires the `close` event the component listens for. Escape cancels
// the topmost modal dialog unless a handler prevented it.
const modal: HTMLDialogElement[] = [];
HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
  modal.push(this);
};
HTMLDialogElement.prototype.close = function close(this: HTMLDialogElement) {
  if (!this.hasAttribute('open')) return;
  this.removeAttribute('open');
  modal.splice(modal.indexOf(this), 1);
  this.dispatchEvent(new Event('close'));
};
window.addEventListener(
  'keydown',
  (e) => {
    if (e.key !== 'Escape') return;
    queueMicrotask(() => {
      const top = modal[modal.length - 1];
      if (e.defaultPrevented || !top) return;
      if (top.dispatchEvent(new Event('cancel', { cancelable: true }))) top.close();
    });
  },
  { capture: true },
);

afterEach(() => {
  modal.length = 0;
  localStorage.clear();
  // Brix's toast queue is module-level state; do not leak it between tests.
  toast.clear();
});
