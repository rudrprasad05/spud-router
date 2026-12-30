/**
 * Finds reserved addresses in the settings of other routers: Pi-hole and dnsmasq, OpenWrt,
 * OPNsense and pfSense, ISC and Kea DHCP, MikroTik, and tables such as those of UniFi.
 * The file is read in the browser and goes nowhere, because it can hold passwords.
 */
import type { Reservation } from "@/lib/api";

const MAC = /\b[0-9a-f]{2}(?:[:-][0-9a-f]{2}){5}\b/i;
const IP = /(?<![\d.])(?:\d{1,3}\.){3}\d{1,3}(?![\d./])/;
const HOST = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i;

function records(text: string): string[] {
  if (/<(staticmap|reservation)\b/.test(text))
    return text.match(/<(staticmap|reservation)\b[\s\S]*?<\/\1>/g) ?? [];
  if (/^\s*config host\b/m.test(text)) return text.split(/^\s*config /m);
  if (/hardware ethernet/.test(text)) return text.split("}");
  if (/"hw-address"/.test(text)) return text.match(/\{[^{}]*\}/g) ?? [];
  return text.split(/\n|"\s*,\s*"/);
}

function nameIn(r: string): string {
  const named =
    /<hostname>([^<]*)</.exec(r) ??
    /option name\s+['"]?([^'"\s]+)/.exec(r) ??
    /host\s+(\S+)\s*\{/.exec(r) ??
    /"hostname"\s*:\s*"([^"]*)"/.exec(r) ??
    /(?:host-name|comment)="?([^"\s]+)/.exec(r);
  const all = named
    ? [named[1]]
    : r
        .replace(/^.*dhcp-host=/, "")
        .split(/[,;\t"[\]]+/)
        .map((f) => f.trim())
        .filter(
          (f) =>
            !MAC.test(f) &&
            !IP.test(f) &&
            !/^(\d+[smhdw]?|infinite|ignore|true|false|hosts\s*=)$/i.test(f),
        );
  return all.map((n) => n.split(".")[0]).find((n) => HOST.test(n)) ?? "";
}

export function findReservations(text: string): Reservation[] {
  const out: Reservation[] = [];
  const seen = new Set<string>();
  for (const r of records(text)) {
    if (/^\s*(#|\/\/)/.test(r)) continue;
    const mac = MAC.exec(r)?.[0].toLowerCase().replaceAll("-", ":");
    const ip = IP.exec(r)?.[0];
    if (!mac || !ip || ip.split(".").some((p) => +p > 255)) continue;
    if (seen.has(mac) || seen.has(ip)) continue;
    const name = nameIn(r);
    const free = name && !seen.has(name.toLowerCase());
    out.push({ mac, ip, name: free ? name : "" });
    seen.add(mac).add(ip);
    if (free) seen.add(name.toLowerCase());
  }
  return out;
}
