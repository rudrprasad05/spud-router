import { describe, expect, it } from "vitest";
import {
  deviceName,
  inside,
  intToIp,
  ipToInt,
  isCard,
  range,
  setLimit,
  wanOrder,
  type Config,
  type Device,
  type Interface,
  type Wan,
} from "@/lib/api";
import { formatGB, formatSpeed, shortAge } from "@/lib/format";

const wan = (mac: string) => ({ mac, name: mac }) as Wan;

describe("addresses", () => {
  it("converts both ways, also above 127", () =>
    expect(intToIp(ipToInt("203.0.113.255"))).toBe("203.0.113.255"));
  it("knows the usable range", () => {
    expect(range("192.168.50.1/24")?.last).toBe(ipToInt("192.168.50.254"));
    expect(range("192.168.50.1/31")).toBeNull();
    expect(range("nonsense")).toBeNull();
  });
  it("excludes the network and broadcast address", () => {
    expect(inside("192.168.50.1/24", "192.168.50.255")).toBe(false);
    expect(inside("192.168.50.1/24", "192.168.50.7")).toBe(true);
    expect(inside("192.168.50.1/24", "192.168.51.7")).toBe(false);
  });
});

describe("configuration", () => {
  it("keeps the owner's order and adds cards without settings last", () => {
    const c = {
      interfaces: { a: "wan", b: "wan", c: "lan", d: "wan" },
      wans: [wan("b"), wan("gone"), wan("a")],
    } as unknown as Config;
    expect(wanOrder(c).map((w) => w.mac)).toEqual(["b", "a", "d"]);
  });
  it("removes a limit that limits nothing", () => {
    const c = { limits: [{ target: "x", down: 1, up: 1 }] } as Config;
    setLimit(c, { target: "x", down: 0, up: 0 });
    expect(c.limits).toEqual([]);
  });
  it("offers bonds, but not the cards inside them", () => {
    const i = (kind: string, master = "") => ({ kind, master }) as Interface;
    expect(isCard(i("bond"))).toBe(true);
    expect(isCard(i("ethernet", "bond0"))).toBe(false);
    expect(isCard(i("vlan"))).toBe(false);
  });
  it("prefers the name the owner gave", () =>
    expect(
      deviceName({ name: "TV", host: "tv-1234", vendor: "X" } as Device),
    ).toBe("TV"));
});

describe("format", () => {
  it("shows speeds and plans the way providers do", () => {
    expect(formatSpeed(1500)).toBe("1.5 Mbit/s");
    expect(formatGB(3e11)).toBe("300.0 GB");
  });
  it("shows an age without the word ago", () =>
    expect(shortAge(0, 300_000)).toBe("5 min"));
});
