import math
from pathlib import Path
from typing import Final

import lxml.etree as ET

from phenix_apps.apps import AppBase
from phenix_apps.apps.otsim.config import Config
from phenix_apps.apps.otsim.device import FEP, FieldDeviceClient, FieldDeviceServer
from phenix_apps.apps.otsim.infrastructure import Infrastructure
from phenix_apps.apps.otsim.logic import Logic
from phenix_apps.apps.otsim.nodered import NodeRed
from phenix_apps.common import utils
from phenix_apps.common.logger import logger

# I/O module settings passed through from `helics` metadata when set, with the
# value types each accepts and how to describe them in an error.
HELICS_IO_SETTINGS: Final = {
    "step-time": ((int, float), "number of seconds"),
    "full-status-steps": ((int,), "integer"),
}


class OTSim(AppBase):
    def __init__(self, name: str, stage: str, dryrun: bool = False) -> None:
        super().__init__(name, stage, dryrun)

        self.otsim_dir: Path = Path(self.exp_dir) / "ot-sim"
        self.otsim_dir.mkdir(parents=True, exist_ok=True)

        self.__init_defaults()

    def __process_helics_broker_metadata(self, md):
        if "helics" in md:
            if "broker" in md["helics"]:
                broker = md["helics"]["broker"]

                if "hostname" in broker:
                    if "|" in broker["hostname"]:
                        hostname, iface = broker["hostname"].split("|", 1)
                    else:
                        hostname = broker["hostname"]
                        iface = None

                    if any(key in broker for key in ["base-fed-count", "dynamic"]):
                        if hostname not in self.brokers:
                            self.brokers[hostname] = {
                                "feds": broker.get("base-fed-count", 0),
                                "dynamic": broker.get("dynamic", False),
                                "log-level": broker.get("log-level", "SUMMARY"),
                                "log-file": broker.get(
                                    "log-file", "/var/log/helics-broker.log"
                                ),
                            }

                        self.brokers[hostname]["feds"] += 1

                    addr = self.extract_node_ip(hostname, iface)

                    # Check to see if helics app is being used. If so, check if ot-sim
                    # broker matches root broker. If not, append default port 24000 to
                    # address so sub broker is used.
                    helics_app = self.extract_app("helics")
                    if helics_app:
                        root_broker = (
                            helics_app.get("metadata", {})
                            .get("broker", {})
                            .get("root", None)
                        )

                        if root_broker:
                            if "|" in root_broker:
                                hostname, iface = root_broker.split("|", 1)
                                root_broker = self.extract_node_ip(hostname, iface)
                            else:
                                root_broker, _ = utils.split_host_port(root_broker)

                            if addr != root_broker:
                                addr += ":24000"

                    return addr
                if "address" in broker:
                    return broker["address"]
        return None

    def __process_scan_rate_metadata(self, md):
        if "helics" in md:
            if "scan-rate" in md["helics"]:
                return md["helics"]["scan-rate"]
            return 5
        return None

    def __helics_option(self, md, name):
        """
        An on/off helics setting; a host value wins over the app value, and an
        unset or null one falls back to it. As with utils.annotation_true, a
        set value is on unless it reads as false; strings are read as YAML
        words, so "on" and "yes" are on and "off" and "no" are off.
        """
        for metadata in (md, self.metadata):
            value = (metadata.get("helics") or {}).get(name)

            if value is None:
                continue

            if isinstance(value, str):
                return value.strip().lower() not in {"", "false", "no", "off", "0"}

            return value not in (False, 0)

        return False

    @staticmethod
    def __process_helics_io_metadata(source, helics):
        # Unset settings are left out so the ot-sim I/O module applies its own
        # defaults.
        settings = {}

        for key, (types, kind) in HELICS_IO_SETTINGS.items():
            value = helics.get(key)

            if value is None:
                continue

            if (
                isinstance(value, bool)
                or not isinstance(value, types)
                or not 0 < value < math.inf
            ):
                raise ValueError(
                    f"ot-sim {source} has an invalid helics.{key} "
                    f"{value!r}: it must be a finite positive {kind}"
                )

            settings[key] = str(value)

        return settings

    def __init_defaults(self):
        self.default_infrastructure: str = self.metadata.get(
            "infrastructure", "power-distribution"
        )

        # Track multiple brokers that need an inject generated, along with their
        # total federate count to be started with and log level/file settings.
        self.brokers: dict = {}

        if "helics" in self.metadata:
            # The `helics.broker` key gets processed by each app host if needed.
            self.default_fed: str = self.metadata["helics"].get("federate", "OpenDSS")
            self.default_endpoint: str = self.metadata["helics"].get(
                "endpoint", f"{self.default_fed}/updates"
            )

            # handle `self.default_endpoint` being set to False
            if self.default_endpoint and "/" not in self.default_endpoint:
                self.default_endpoint = f"{self.default_fed}/{self.default_endpoint}"

            self.end_time: str = str(self.metadata["helics"].get("end-time", 36000))

        else:
            self.default_fed: str = "OpenDSS"
            self.default_endpoint: str = "OpenDSS/updates"
            self.end_time: str = str(36000)

    # Function used to configure all devices that could have node-red as a
    # metadata tag (fd-client, fep, etc.)
    def __config_node_red(self, device, config):
        if "node-red" in device.metadata:
            nodered = NodeRed.parse_metadata(device.metadata)

            module = ET.Element("module", {"name": "node-red"})
            module.text = "ot-sim-node-red-module {{config_file}}"

            config.append_to_root(nodered.root)
            config.append_to_cpu(module)

            inject = nodered.needs_inject()
            if inject:
                self.add_inject(hostname=device.hostname, inject=inject)

    def pre_start(self):
        logger.info(f"Starting user application: {self.name}")

        # A host's `helics` block overrides these per setting.
        app_io_settings = self.__process_helics_io_metadata(
            "app metadata", self.metadata.get("helics") or {}
        )

        ot_devices = {}
        mappings = self.metadata.get("infrastructures", {})

        templates = utils.abs_path(__file__, "templates/")
        # Field device, assumed to use the I/O module that acts as a HELICS
        # federate. Will use default I/O federate provided in app metadata if
        # not provided as part of the device name(s).
        servers = self.extract_nodes_type("fd-server", False)
        broker_addr_wait = {}  # {broker_addr:wait_file}

        for server in servers:
            md = server.metadata
            infra = md.get("infrastructure", self.default_infrastructure)

            host_io_settings = self.__process_helics_io_metadata(
                f"host '{server.hostname}'", md.get("helics") or {}
            )

            config = Config(self.metadata)
            injects = config.init_xml_root(server.metadata)

            for inject in injects:  # will at least be an empty list
                self.add_inject(hostname=server.hostname, inject=inject)

            device = FieldDeviceServer(server, infra)
            device.process(mappings)
            device.configure(config)

            ot_devices[server.hostname] = device

            # dict[name, device_dict] -- name could be namespaced by federate
            devices = {}
            proto_devs = []

            if "dnp3" in md:
                if isinstance(md["dnp3"], dict):
                    proto_devs += md["dnp3"].get("devices", [])
                else:
                    proto_devs += md["dnp3"]

            if "modbus" in md:
                if isinstance(md["modbus"], dict):
                    proto_devs += md["modbus"].get("devices", [])
                else:
                    proto_devs += md["modbus"]

            for device in proto_devs:
                assert "name" in device
                assert "type" in device

                if "/" not in device["name"]:
                    device["name"] = f"{self.default_fed}/{device['name']}"

                if "endpoint" not in device:
                    device["endpoint"] = self.default_endpoint

                # handle `endpoint` for this device being set to False
                if device["endpoint"] and "/" not in device["endpoint"]:
                    fed = device["name"].split("/")[0]
                    device["endpoint"] = f"{fed}/{device['endpoint']}"

                if device["name"] in devices:
                    assert devices[device["name"]] == device
                else:
                    devices[device["name"]] = device

            if len(devices) > 0:
                infrastructure = Infrastructure(mappings)

                io = ET.Element("io", {"name": "helics-federate"})
                broker = ET.SubElement(io, "broker-endpoint")
                federate = ET.SubElement(io, "federate-name")
                log_level = ET.SubElement(io, "federate-log-level")
                end_time = ET.SubElement(io, "end-time")

                end_time.text = self.end_time

                # Written only when asked for, so configs stay as they were.
                for option in ("reconnectable", "reentrant"):
                    if self.__helics_option(md, option):
                        ET.SubElement(io, option).text = "true"

                for key, value in (app_io_settings | host_io_settings).items():
                    ET.SubElement(io, key).text = value

                if "helics" in md:
                    if "broker" in md["helics"]:
                        addr = self.__process_helics_broker_metadata(md)
                    else:
                        addr = self.__process_helics_broker_metadata(self.metadata)

                    assert addr
                    broker.text = addr

                    if "federate" in md["helics"]:
                        if isinstance(md["helics"]["federate"], str):
                            federate.text = md["helics"]["federate"]
                            log_level.text = "SUMMARY"
                        else:
                            federate.text = md["helics"]["federate"].get(
                                "name", server.hostname
                            )
                            log_level.text = md["helics"]["federate"].get(
                                "log-level", "SUMMARY"
                            )
                    else:
                        federate.text = server.hostname
                        log_level.text = "SUMMARY"

                else:
                    addr = self.__process_helics_broker_metadata(self.metadata)
                    assert addr

                    broker.text = addr
                    federate.text = server.hostname
                    log_level.text = "SUMMARY"

                infrastructure.io_module_xml(io, infra, devices)

                config.append_to_root(io)

                module = ET.Element("module", {"name": "i/o"})
                module.text = "ot-sim-io-module {{config_file}}"

                config.append_to_cpu(module)

                annotation = [{"broker": addr, "fed-count": 1}]
                self.add_annotation(server.hostname, "helics/federate", annotation)
                # if we are not using the helics app add the wait script
                if not self.extract_app("helics") and ":24000" not in addr:
                    if addr not in broker_addr_wait:
                        wait_file = (
                            self.otsim_dir / f"wait-broker-{len(broker_addr_wait)}.sh"
                        )  # just need a unique name
                        try:
                            host, port = utils.split_host_port(addr)
                        except ValueError as ex:
                            raise ValueError(
                                f"'{server.hostname}' has an invalid broker: {ex}"
                            ) from None
                        with wait_file.open("w") as f:
                            utils.mako_serve_template(
                                "wait_broker.mako",
                                templates,
                                f,
                                broker_host=host,
                                broker_port=port or 23404,
                            )
                        broker_addr_wait[addr] = str(wait_file)

                    dst = "/etc/phenix/startup/5-wait-broker.sh"
                    self.add_inject(
                        hostname=server.hostname,
                        inject={"src": broker_addr_wait[addr], "dst": dst},
                    )

            if "logic" in md:
                logic = Logic.parse_metadata(md)

                if logic:
                    module = ET.Element("module", {"name": "logic"})
                    module.text = "ot-sim-logic-module {{config_file}}"

                    config.append_to_root(logic.root)
                    config.append_to_cpu(module)

            self.__config_node_red(server, config)

            utils.validate_hostname(server.hostname)
            config_file = utils.safe_join(self.otsim_dir, f"{server.hostname}.xml")

            config.to_file(config_file)
            self.add_inject(
                hostname=server.hostname,
                inject={"src": str(config_file), "dst": "/etc/ot-sim/config.xml"},
            )

        # Front-end processor (FEP), assumed to act as a protocol gateway or
        # proxy via two or more protocol modules acting in client/server
        # configurations. Also assumed to **not** include an I/O module.
        feps = self.extract_nodes_type("fep", False)

        # Preload all the FEPs so they can force downstream FEPs to process their
        # configs during their own processing.
        scan_rate_from_md = self.__process_scan_rate_metadata(self.metadata)

        for fep in feps:
            if scan_rate_from_md is not None:
                ot_devices[fep.hostname] = FEP(fep, {"scan-rate": scan_rate_from_md})
            else:
                ot_devices[fep.hostname] = FEP(fep)

        for fep in feps:
            config = Config(self.metadata)
            injects = config.init_xml_root(fep.metadata)

            for inject in injects:  # will at least be an empty list
                self.add_inject(hostname=fep.hostname, inject=inject)

            device = ot_devices[fep.hostname]
            device.process(ot_devices)
            device.configure(config, ot_devices)

            if "logic" in fep.metadata:
                logic = Logic.parse_metadata(fep.metadata)

                if logic:
                    module = ET.Element("module", {"name": "logic"})
                    module.text = "ot-sim-logic-module {{config_file}}"

                    config.append_to_root(logic.root)
                    config.append_to_cpu(module)

            self.__config_node_red(fep, config)

            utils.validate_hostname(fep.hostname)
            config_file = utils.safe_join(self.otsim_dir, f"{fep.hostname}.xml")

            config.to_file(config_file)
            self.add_inject(
                hostname=fep.hostname,
                inject={"src": str(config_file), "dst": "/etc/ot-sim/config.xml"},
            )

        # Field device client, acting as a protocol client via one or more protocol
        # modules. Also assumed to **not** include an I/O module.
        clients = self.extract_nodes_type("fd-client", False)
        client_scan_rate = self.metadata.get("helics", {}).get("scan-rate")

        # By this point, all the FEPs each client will potentially talk to should
        # have already been configured.

        for client in clients:
            config = Config(self.metadata)
            injects = config.init_xml_root(client.metadata)

            for inject in injects:  # will at least be an empty list
                self.add_inject(hostname=client.hostname, inject=inject)

            device = FieldDeviceClient(client, {"scan-rate": client_scan_rate})
            device.process(ot_devices)
            device.configure(config, ot_devices)

            ot_devices[client.hostname] = device

            if "logic" in client.metadata:
                logic = Logic.parse_metadata(client.metadata)

                if logic:
                    module = ET.Element("module", {"name": "logic"})
                    module.text = "ot-sim-logic-module {{config_file}}"

                    config.append_to_root(logic.root)
                    config.append_to_cpu(module)

            self.__config_node_red(client, config)

            utils.validate_hostname(client.hostname)
            config_file = utils.safe_join(self.otsim_dir, f"{client.hostname}.xml")

            config.to_file(config_file)
            self.add_inject(
                hostname=client.hostname,
                inject={"src": str(config_file), "dst": "/etc/ot-sim/config.xml"},
            )

        # Create and inject config files for any brokers specified in the app
        # metadata.

        for hostname, cfg in self.brokers.items():
            utils.validate_hostname(hostname)
            start_file = utils.safe_join(self.otsim_dir, f"{hostname}-helics-broker.sh")

            with start_file.open("w") as f:
                utils.mako_serve_template("helics_broker.mako", templates, f, cfg=cfg)

            self.add_inject(
                hostname=hostname,
                inject={
                    "src": str(start_file),
                    "dst": "/etc/phenix/startup/90-helics-broker.sh",
                },
            )

        logger.info(f"Started user application: {self.name}")
