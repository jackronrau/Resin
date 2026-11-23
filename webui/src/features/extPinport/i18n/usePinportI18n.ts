import { useI18n } from "../../../i18n";
import { EXT_PINPORT_ZH_TO_EN } from "./index";

const translations: Readonly<Partial<Record<string, string>>> = EXT_PINPORT_ZH_TO_EN;

export function usePinportI18n() {
  const { t, isEnglish } = useI18n();
  return (key: string, options?: Record<string, unknown>) =>
    t(isEnglish ? translations[key] ?? key : key, options);
}
