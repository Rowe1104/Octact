import { useCallback, useSyncExternalStore } from "react";
import {
  formatMessage,
  getLocaleSnapshot,
  setLocalePreference,
  subscribeLocale,
  type Locale,
  type LocalePreference,
  type MessageKey,
} from "./i18n.ts";

export type Translator = (
  key: MessageKey,
  params?: Record<string, string | number>,
) => string;

export function useI18n(): {
  locale: Locale;
  preference: LocalePreference;
  setPreference: (next: LocalePreference) => void;
  t: Translator;
} {
  const { locale, preference } = useSyncExternalStore(
    subscribeLocale,
    getLocaleSnapshot,
    getLocaleSnapshot,
  );
  const t = useCallback<Translator>(
    (key, params) => formatMessage(locale, key, params),
    [locale],
  );
  return { locale, preference, setPreference: setLocalePreference, t };
}
