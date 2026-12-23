import { signal } from "nsgo";

// Shared with the shell without importing the live page components at startup.
export const logsSearchActive = signal(false);
export const logsPaused = signal(false);
export const connectionsPaused = signal(false);
