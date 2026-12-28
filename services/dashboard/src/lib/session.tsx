import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { ApiError, getMe, type Me } from "../api/client";

const STORAGE_KEY = "paws.apiKey";

// sessionStorage: the key disappears when the tab is closed and is not shared between tabs.
// Any script on the page can read it, so the app must never render untrusted HTML.
function readStored(): string | null {
  try {
    return sessionStorage.getItem(STORAGE_KEY);
  } catch {
    return null; // storage blocked: the session lasts until the page is reloaded
  }
}

function writeStored(key: string | null): void {
  try {
    if (key) sessionStorage.setItem(STORAGE_KEY, key);
    else sessionStorage.removeItem(STORAGE_KEY);
  } catch {
    /* storage unavailable */
  }
}

interface Session {
  key: string | null;
  me: Me | null;
  ready: boolean; // the stored key (if any) has been checked
  login: (key: string) => Promise<void>;
  logout: () => void;
  replaceKey: (newKey: string) => Promise<void>;
  /** Turns an error into a message for the user; signs out when the API says the key is no longer valid. */
  reportError: (e: unknown) => string;
}

const Ctx = createContext<Session | null>(null);

export function SessionProvider({ children }: { children: ReactNode }) {
  const [key, setKey] = useState<string | null>(() => readStored());
  const [me, setMe] = useState<Me | null>(null);
  const [ready, setReady] = useState(false);

  const logout = useCallback(() => {
    writeStored(null);
    setKey(null);
    setMe(null);
  }, []);

  // Validate a key from a previous page load once, on start.
  useEffect(() => {
    let cancelled = false;
    const stored = readStored();
    if (!stored) {
      setReady(true);
      return;
    }
    getMe(stored)
      .then((m) => {
        if (!cancelled) setMe(m);
      })
      .catch((e) => {
        if (!cancelled && e instanceof ApiError && e.status === 401) logout();
      })
      .finally(() => {
        if (!cancelled) setReady(true);
      });
    return () => {
      cancelled = true;
    };
  }, [logout]);

  const login = useCallback(async (raw: string) => {
    const k = raw.trim();
    const m = await getMe(k); // throws ApiError(401) for a bad key
    writeStored(k);
    setKey(k);
    setMe(m);
  }, []);

  const replaceKey = useCallback(async (newKey: string) => {
    writeStored(newKey);
    setKey(newKey);
    setMe(await getMe(newKey));
  }, []);

  const reportError = useCallback(
    (e: unknown) => {
      if (e instanceof ApiError) {
        if (e.status === 401) {
          logout();
          return "Your session is no longer valid. Please sign in again.";
        }
        return e.message;
      }
      if (e instanceof TypeError) {
        return "Cannot reach the API. Is control-plane running, and is this origin allowed by CORS?";
      }
      return "Unexpected error.";
    },
    [logout],
  );

  const value = useMemo(
    () => ({ key, me, ready, login, logout, replaceKey, reportError }),
    [key, me, ready, login, logout, replaceKey, reportError],
  );
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useSession(): Session {
  const s = useContext(Ctx);
  if (!s) throw new Error("useSession must be used inside SessionProvider");
  return s;
}