import { useCallback, useEffect, useRef, useState } from "react";
import { ApiRequestError } from "@/lib/api/client";
import { DraftRef, saveTgDraft, TgOutgoing } from "./tg-app-api";

interface SaveAttempt {
  key: string;
  payload: TgOutgoing;
}

type DraftState =
  | "empty"
  | "editing"
  | "saving"
  | "saved"
  | "incomplete"
  | "local"
  | "error"
  | "expired"
  | "conflict";

// An editor belongs to one mailbox for its entire lifetime. Serialize writes:
// IMAP replaces the previous UID on every save, including explicit retries.
export function useTgDraft(
  mailboxId: number,
  source: DraftRef | undefined,
  payload: TgOutgoing,
  hasInput: boolean,
  enabled: boolean,
  busy: boolean,
  linkId?: number,
) {
  const version = useRef(source);
  const previous = useRef<TgOutgoing | undefined>(source ? payload : undefined);
  const pending = useRef<SaveAttempt | null>(null);
  const saving = useRef<Promise<void> | null>(null);
  const locked = useRef(false);
  const [status, setStatus] = useState<DraftState>(source ? "saved" : "empty");
  const [retry, setRetry] = useState(0);
  const complete = [
    ...payload.to,
    ...(payload.cc ?? []),
    ...(payload.bcc ?? []),
  ].every((a) => /^[^\s@]+@[^\s@]+$/.test(a));

  const conflict = useCallback(() => {
    locked.current = true;
    setStatus("conflict");
  }, []);

  const expire = useCallback(() => {
    locked.current = true;
    setStatus("expired");
  }, []);

  const save = useCallback(
    async (target: TgOutgoing) => {
      while (saving.current) await saving.current;
      if (locked.current) throw new Error("DRAFT_CHANGED");
      if (!pending.current && previous.current === target) return;
      const run = async () => {
        setStatus("saving");
        // An ambiguous response must be retried with exactly the same content
        // and key before a subsequent edit can reference its replacement UID.
        while (pending.current || previous.current !== target) {
          const attempt: SaveAttempt = pending.current ?? {
            key: crypto.randomUUID(),
            payload: target,
          };
          pending.current = attempt;
          try {
            version.current = await saveTgDraft(
              mailboxId,
              attempt.key,
              attempt.payload,
              version.current,
              linkId,
            );
            previous.current = attempt.payload;
            pending.current = null;
          } catch (e) {
            if (e instanceof ApiRequestError && e.status === 401) expire();
            else if (
              e instanceof ApiRequestError &&
              (e.code === "DRAFT_CHANGED" ||
                (e.status === 404 && version.current))
            )
              conflict();
            else {
              if (
                e instanceof RangeError ||
                (e instanceof ApiRequestError &&
                  [400, 403, 413, 422].includes(e.status))
              )
                pending.current = null;
              setStatus("error");
            }
            throw e;
          }
        }
        setStatus("saved");
      };
      const attempt = run().finally(() => {
        saving.current = null;
      });
      saving.current = attempt;
      await attempt;
    },
    [mailboxId, conflict, expire, linkId],
  );

  useEffect(() => {
    if (busy || locked.current) return;
    if (!hasInput) {
      setStatus("empty");
      return;
    }
    if (!enabled) {
      setStatus("local");
      return;
    }
    if (!complete) {
      setStatus("incomplete");
      return;
    }
    if (previous.current === payload && !pending.current) {
      setStatus("saved");
      return;
    }
    setStatus("editing");
    const timer = window.setTimeout(
      () => void save(payload).catch(() => {}),
      650,
    );
    return () => window.clearTimeout(timer);
  }, [busy, hasInput, enabled, complete, payload, retry, save]);

  const beforeSend = async () => {
    if (!complete) {
      setStatus("incomplete");
      throw new Error("DRAFT_INCOMPLETE");
    }
    if (saving.current) await saving.current;
    if (locked.current) throw new Error("DRAFT_CHANGED");
    // A first submission directly creates its own recoverable server draft.
    if (version.current || pending.current) await save(payload);
    return version.current;
  };
  return {
    status:
      status === "saved" && payload !== previous.current ? "editing" : status,
    savedCurrent:
      !!version.current && previous.current === payload && !pending.current,
    beforeSend,
    expire,
    conflict,
    version,
    retry: () => setRetry((n) => n + 1),
    saveCopy: () => {
      pending.current = null;
      locked.current = false;
      version.current = undefined;
      previous.current = undefined;
      setStatus("editing");
      setRetry((n) => n + 1);
    },
  };
}
