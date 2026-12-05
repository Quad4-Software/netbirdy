import { cleanup } from "@testing-library/react";
import { afterEach, vi } from "vitest";

// React Testing Library only auto-cleans when test framework globals are
// injected, and this project imports from "vitest" explicitly. Without
// cleanup, mounted trees survive their test and React can flush scheduled
// work after vitest has torn the jsdom environment down, which surfaces in
// CI as "window is not defined" from react-dom's scheduler.
afterEach(() => {
  cleanup();
});

// A test that forgets to restore real timers leaves dangling fake timers
// behind for the files that share its worker. Reset unconditionally so one
// bad test cannot poison the rest of the run.
afterEach(() => {
  vi.useRealTimers();
});
