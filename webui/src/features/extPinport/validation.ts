const MAX_LABEL_RUNES = 128;
const CONTROL_CHARACTER = /\p{Cc}/u;
const IPV4_OCTET = /^(0|[1-9][0-9]{0,2})$/;

export function validateLabel(label: string): boolean {
  return [...label].length <= MAX_LABEL_RUNES && !CONTROL_CHARACTER.test(label);
}

export function validateBatchLabelPrefix(prefix: string, count: number): boolean {
  return prefix === "" || validateLabel(prefix + "-" + count);
}

export function validateIPv4(ip: string): boolean {
  const octets = ip.split(".");
  return octets.length === 4 && octets.every((part) => IPV4_OCTET.test(part) && Number(part) <= 255);
}

function isIntegerInRange(value: number, min: number, max: number): boolean {
  return Number.isInteger(value) && value >= min && value <= max;
}

export function validatePort(port?: number): boolean {
  return port === undefined || isIntegerInRange(port, 1, 65535);
}

export function validateCount(count: number): boolean {
  return isIntegerInRange(count, 1, 100);
}

export function validateMinScore(score?: number): boolean {
  return score === undefined || isIntegerInRange(score, 0, 100);
}
