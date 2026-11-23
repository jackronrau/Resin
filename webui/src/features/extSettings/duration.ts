export const SECOND = 1_000_000_000n;
export const HOUR = 3600n * SECOND;

const UNITS = {
  ns: 1n,
  us: 1000n,
  "µs": 1000n,
  "μs": 1000n,
  ms: 1_000_000n,
  s: SECOND,
  m: 60n * SECOND,
  h: HOUR,
} as const;

const MAX_MAGNITUDE = 1n << 63n;

function fractionNanoseconds(digits: string, unit: bigint): bigint {
  // Go caps the fractional accumulator and scales it with float64.
  let fraction = 0n;
  let scale = 1;
  for (const digit of digits) {
    if (fraction > (MAX_MAGNITUDE - 1n) / 10n) break;
    const next = fraction * 10n + BigInt(digit);
    if (next > MAX_MAGNITUDE) break;
    fraction = next;
    scale *= 10;
  }
  return BigInt(Math.trunc(Number(fraction) * (Number(unit) / scale)));
}

export function parseDuration(input: string): bigint {
  const negative = input.startsWith("-");
  const unsigned = negative || input.startsWith("+") ? input.slice(1) : input;
  if (unsigned === "0") return 0n;

  const component = /([0-9]*)(?:\.([0-9]*))?(ns|us|µs|μs|ms|s|m|h)/y;
  const invalid = () => new Error("invalid duration");
  let total = 0n;
  let offset = 0;
  while (offset < unsigned.length) {
    const match = component.exec(unsigned);
    if (!match) throw invalid();
    const [, whole, fraction = "", suffix] = match;
    if (!whole && !fraction) throw invalid();

    const unit = UNITS[suffix as keyof typeof UNITS];
    const value = BigInt(whole) * unit + fractionNanoseconds(fraction, unit);
    if (value > MAX_MAGNITUDE) throw invalid();
    total = BigInt.asUintN(64, total + value);
    if (total > MAX_MAGNITUDE) throw invalid();
    offset = component.lastIndex;
  }
  if (!offset || (!negative && total === MAX_MAGNITUDE)) throw invalid();
  return negative ? -total : total;
}
