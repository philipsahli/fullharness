import { useCallback, useRef, useState } from "react";
import { get } from "./api";

// LastRead is what fh keeps of one API read, such as one Project's board
// (ADR 0015). A tab shows data at once when it opens again and reads in the
// background; a failed read leaves data as it is.
export type LastRead<T> = {
  data?: T; // the last good read; undefined until the first one arrives
  at?: number; // when data arrived (ms)
  failedAt?: number; // when the newest read failed; undefined while it is good
  reading: number; // how many reads run now
  seq: number; // the read that data or failedAt is from
};

// LastReads holds one LastRead per key. It lives in App, so it outlasts the
// tabs, which unmount on a tab switch. It is in memory only: a page reload
// starts empty, and nothing goes to localStorage.
export type LastReads<T> = {
  entries: Record<string, LastRead<T>>;
  // read gets url and keeps the answer under key. It resolves to the data,
  // or to undefined when the read failed.
  read: (key: string, url: string) => Promise<T | undefined>;
};

const none: LastRead<never> = { reading: 0, seq: 0 };

export function lastRead<T>(reads: LastReads<T>, key: string): LastRead<T> {
  return reads.entries[key] ?? none;
}

export function useLastReads<T>(): LastReads<T> {
  const [entries, setEntries] = useState<Record<string, LastRead<T>>>({});
  const started = useRef(0);
  const read = useCallback(async (key: string, url: string) => {
    const seq = ++started.current;
    const change = (f: (e: LastRead<T>) => LastRead<T>) =>
      setEntries((all) => ({ ...all, [key]: f(all[key] ?? none) }));
    change((e) => ({ ...e, reading: e.reading + 1 }));
    const data = await get<T>(url);
    const now = Date.now();
    change((e) => {
      const done = { ...e, reading: e.reading - 1 };
      // Refresh can overtake a poll that is still running: the poll's older
      // answer must not replace the newer one.
      if (seq < e.seq) return done;
      return data
        ? { ...done, seq, data, at: now, failedAt: undefined }
        : { ...done, seq, failedAt: now };
    });
    return data;
  }, []);
  return { entries, read };
}

// failedNote is the notice for a tab whose newest read failed. what says
// which read. With data on screen it adds how old the data was at that
// failed read; each poll that fails counts the age again.
export function failedNote(what: string, last: LastRead<unknown>): string {
  const again = "fh tries again in a minute.";
  if (last.at === undefined || last.failedAt === undefined) return `${what} ${again}`;
  const min = Math.floor((last.failedAt - last.at) / 60_000);
  const age = min < 1 ? "less than 1 min" : `${min} min`;
  return `${what} Last read ${age} ago. ${again}`;
}
