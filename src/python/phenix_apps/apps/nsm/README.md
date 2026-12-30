# NSM App

Configure network security monitoring VMs built from the phenix-images `kali-purple` image, which runs [Malcolm](https://github.com/idaholab/Malcolm) (Arkime, Zeek, Suricata, OpenSearch) and [parseus](https://github.com/sandialabs/parseus) side by side. In pre-start the app gives each listed VM an `/etc/phenix/nsm.env` (mode 0600) that the image reads on first boot:

* the interface to sniff: Malcolm's Arkime, Zeek and Suricata, parseus's Zeek and the host's Suricata (Emerging Threats Open rules, refreshed daily) all capture on it;
* the admin login for Malcolm's web UI, `https://<vm>/` (port 443);
* which parseus integrations to install, and the address and ports its web UI listens on, `https://<vm>:8443/` by default.

The image does the installing; this app only tells it how. A VM with no `nsm.env` still works: it captures on the first interface with no IPv4 address (a mirror port), else the default route's, Malcolm's admin is `admin` with a random password in `/root/malcolm-admin-password`, and parseus installs the integrations baked into the image with its UI on 127.0.0.1, ports 8443 and 8080.

What it writes for each VM is also kept in the experiment directory, `nsm/<hostname>.env`.

```
name:   nsm
exe:    phenix-app-nsm
stages: pre-start
```

## Metadata

#### App level:

| Field | Type | Default | Meaning |
|---|---|---|---|
| `malcolm.admin_user` | account name | `admin` | Malcolm web UI login |
| `malcolm.admin_password` | 8-127 printable characters | random, set by the image | Its password. The image hashes it and then deletes it from `nsm.env` |
| `malcolm.ics` | bool | `true` | Load the ICSNPP parsers in Malcolm's Zeek (Modbus, DNP3, EtherNet/IP, BACnet, S7comm, OPC UA, ICCP/TASE.2, SLMP and more). Run `ics-parsers-check` on the VM to see what each Zeek loaded |
| `malcolm.ics_best_guess` | bool | `true` | With `ics`, also label ICS protocols Zeek has no parser for by their ports |
| `parseus.integrations` | list of names | `[zeek]` | parseus integrations to install, such as `gpib`, `winlog` and `zeek`. `[]` installs none |
| `parseus.expose_ui` | bool | `true` | Serve the parseus web UI on the VM's address: `ui_interface`, else its first static address that is not the capture interface. `false` keeps it on 127.0.0.1 |
| `parseus.https_port` | port | `8443` | parseus web UI's HTTPS port. Not 443, which is Malcolm's |
| `parseus.http_port` | port | `8080` | parseus web UI's HTTP port (redirects to HTTPS). Not 443 |

#### `hosts:` blocks:

Only VMs listed under `hosts` are configured.

| Field | Type | Default | Meaning |
|---|---|---|---|
| `capture_interface` | topology interface name | the mirror app's `interface` for this VM, else auto-picked by the image | The interface to sniff, usually a mirror or tap port with `proto: manual` |
| `ui_interface` | topology interface name | | The interface whose static IPv4 address serves the parseus web UI. Wins over `expose_ui: false`. Cannot be the capture interface, or a `dhcp`, `manual` or `qinq` interface, because phenix sets no address on those. Malcolm's UI listens on every address |
| `malcolm` | block, as above | app level | Replaces the app-level `malcolm` block for this VM |
| `parseus` | block, as above | app level | Replaces the app-level `parseus` block for this VM |

The capture interface is passed by its position in the node's `network.interfaces`, which is how phenix's own startup script finds each interface in the guest, so the name in the topology does not need to match the guest's name for it.

A listed VM must be a booting Linux VM that takes injects: the app refuses external nodes, `do_not_boot`, the `disable-injects` label, `inject_partition: 0` and `snapshot: false`.

> [!NOTE]
> `nsm.env` is read once, on the VM's first boot, when Malcolm and parseus install. Changing the app's metadata later does not reconfigure a VM that has already installed.

> [!TIP]
> Malcolm and parseus together want 8+ cores and 32 GB of RAM on the VM (`hardware.vcpus`, `hardware.memory: 32768`).

## Examples

With the [mirror app](https://github.com/sandialabs/sceptre-phenix/tree/main/src/go/cmd/phenix-app-mirror) sending `EXP` traffic to the VM's `span` interface, listing the VM is all the nsm app needs:

```yaml
apps:
  - name: mirror
    metadata:
      version: v1
    hosts:
      - hostname: purple
        metadata:
          interface: span
          vlans: [EXP]
  - name: nsm
    hosts:
      - hostname: purple
```

Everything set, without the mirror app:

```yaml
apps:
  - name: nsm
    metadata:
      malcolm:
        admin_user: analyst
        admin_password: "Tr0ub4dor&3!!"
      parseus:
        integrations: [zeek, winlog]
        https_port: 9443
    hosts:
      - hostname: purple
        metadata:
          capture_interface: span
          ui_interface: mgmt
```

With topology interfaces like these on the VM:

```yaml
network:
  interfaces:
    - name: mgmt
      vlan: MGMT
      address: 10.0.0.5
      mask: 24
      proto: static
      type: ethernet
    - name: span
      vlan: SPAN
      proto: manual
      type: ethernet
```

## Checking Results

* parseus installs first: `journalctl -u parseus-install` in the VM; `/etc/phenix/parseus-install.ini` shows the settings it used.
* Malcolm: `journalctl -u malcolm-install`. Without an offline bundle baked into the image the first boot pulls about 15 GB of images, so it takes a while; `/var/lib/malcolm-phenix/installed` exists once it is up.
* ICS parsers: `sudo ics-parsers-check` lists Malcolm's ICS switches, the ICSNPP packages in each of Malcolm's Zeek containers and parseus's icsnpp-modbus, and exits non-zero if one is off or missing.
* Suricata on the host: `systemctl status suricata` shows the interface it runs on; `suricata-update list-enabled-sources` shows `et/open`.
