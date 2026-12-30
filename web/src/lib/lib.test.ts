import { describe, expect, it } from "vitest";
import {
  deviceName,
  freeAddress,
  networkOf,
  peerFile,
  removeNetwork,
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

describe("remote access", () => {
  it("finds a free address", () => {
    expect(freeAddress("10.8.0.1/24", ["10.8.0.2", "10.8.0.4"])).toBe(
      "10.8.0.3",
    );
    expect(freeAddress("10.8.0.1/30", ["10.8.0.2"])).toBeNull();
  });
  it("writes the network of an address", () =>
    expect(networkOf("192.168.50.1/23")).toBe("192.168.50.0/23"));
  it("puts IPv6 hosts in brackets", () =>
    expect(
      peerFile({
        privateKey: "a",
        ip: "10.8.0.2",
        dns: "10.8.0.1",
        serverKey: "b",
        host: "2001:db8::1",
        port: 51820,
        allowed: ["0.0.0.0/0"],
      }),
    ).toContain("Endpoint = [2001:db8::1]:51820\n"));
  it("removes everything that names a network", () => {
    const c = {
      networks: [{ id: "a" }, { id: "b" }],
      rules: [
        { from: "a", to: "b" },
        { from: "b", to: "internet" },
      ],
      limits: [{ target: "network:a" }],
      paths: [{ target: "network:a" }],
      dns: { filter: { free: ["network:a", "network:b"] } },
      schedules: [
        { targets: ["network:a"] },
        { targets: ["network:a", "network:b"] },
      ],
    } as unknown as Config;
    removeNetwork(c, "a");
    expect(
      [c.networks, c.rules, c.limits, c.paths].map((l) => l.length),
    ).toEqual([1, 1, 0, 0]);
    expect(c.schedules).toEqual([{ targets: ["network:b"] }]);
    expect(c.dns.filter.free).toEqual(["network:b"]);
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
