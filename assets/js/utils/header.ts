// Header values must be ASCII: browsers send latin1 and the Android app rejects anything else.
// Other values go as RFC 2047 encoded word, which the server decodes for password headers.
export function encodeHeaderValue(value: string): string {
  if (/^[\x20-\x7e]*$/.test(value) && !value.includes("=?")) return value;
  const bytes = new TextEncoder().encode(value);
  return `=?UTF-8?B?${btoa(String.fromCharCode(...bytes))}?=`;
}
