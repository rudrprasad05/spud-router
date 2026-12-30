import { describe, expect, it } from "vitest";
import { findReservations } from "@/lib/import";

const want = [
  { mac: "02:00:5e:10:00:01", ip: "192.168.50.10", name: "nas" },
  { mac: "02:00:5e:10:00:02", ip: "192.168.50.11", name: "printer" },
];
const files: Record<string, string> = {
  dnsmasq: `# dhcp-host=02:00:5e:10:00:09,192.168.50.99,old
dhcp-host=02:00:5E:10:00:01,192.168.50.10,nas
dhcp-host=set:x,02:00:5e:10:00:02,192.168.50.11,printer,24h`,
  "Pi-hole 6": `  hosts = [ "02:00:5e:10:00:01,192.168.50.10,nas", "02:00:5e:10:00:02,192.168.50.11,printer" ]`,
  OpenWrt: `config dnsmasq
	option domain 'lan'
config host
	option name 'nas'
	option ip '192.168.50.10'
	option mac '02:00:5E:10:00:01'
config host
	option mac '02:00:5e:10:00:02'
	option name 'printer'
	option ip '192.168.50.11'`,
  OPNsense: `<opnsense><dhcpd><lan><range><from>192.168.50.100</from></range>
<staticmap><mac>02:00:5e:10:00:01</mac><ipaddr>192.168.50.10</ipaddr><hostname>nas</hostname></staticmap>
<staticmap><mac>02:00:5e:10:00:02</mac><ipaddr>192.168.50.11</ipaddr><hostname>printer</hostname></staticmap></lan></dhcpd></opnsense>`,
  "Kea in OPNsense": `<reservation uuid="1"><ip_address>192.168.50.10</ip_address><hw_address>02:00:5e:10:00:01</hw_address><hostname>nas</hostname></reservation>
<reservation uuid="2"><ip_address>192.168.50.11</ip_address><hw_address>02:00:5e:10:00:02</hw_address><hostname>printer</hostname></reservation>`,
  Kea: `{"reservations":[{"hw-address":"02:00:5e:10:00:01","ip-address":"192.168.50.10","hostname":"nas"},{"hw-address":"02:00:5e:10:00:02","ip-address":"192.168.50.11","hostname":"printer"}]}`,
  ISC: `host nas { hardware ethernet 02:00:5e:10:00:01; fixed-address 192.168.50.10; }
host printer {
  hardware ethernet 02:00:5e:10:00:02;
  fixed-address 192.168.50.11;
}`,
  MikroTik: `/ip dhcp-server lease
add address=192.168.50.10 comment=nas mac-address=02:00:5E:10:00:01 server=dhcp1
add address=192.168.50.11 comment="printer" mac-address=02:00:5E:10:00:02`,
  table: `Name,MAC Address,Fixed IP
nas,02-00-5e-10-00-01,192.168.50.10
printer,02-00-5e-10-00-02,192.168.50.11`,
};

describe("reservations of other routers", () => {
  for (const [name, text] of Object.entries(files))
    it(`reads ${name}`, () => expect(findReservations(text)).toEqual(want));
  it("finds nothing in other text", () =>
    expect(
      findReservations("hello 192.168.1.1\n300.1.1.1 02:00:5e:10:00:01"),
    ).toEqual([]));
});
