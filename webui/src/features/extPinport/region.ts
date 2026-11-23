import { getRegionName } from "../nodes/regions";
import { PINPORT_EMPTY } from "./format";

export function formatRegion(region?: string | null): string {
  if (!region) return PINPORT_EMPTY;

  const code = region.toUpperCase();
  if (!/^[A-Z]{2}$/.test(code)) return region;

  const flag = String.fromCodePoint(...[...code].map((letter) => letter.charCodeAt(0) + 127397));
  const name = getRegionName(code);
  return name ? `${flag} ${code} (${name})` : `${flag} ${code}`;
}
