from pathlib import Path

from phenix_apps.apps import AppBase
from phenix_apps.common import utils
from phenix_apps.common.logger import logger


class Helics(AppBase):
    def __init__(self, name: str, stage: str, dryrun: bool = False) -> None:
        super().__init__(name, stage, dryrun)

        self.helics_dir: Path = Path(self.exp_dir) / "helics"
        self.helics_dir.mkdir(parents=True, exist_ok=True)

    def pre_start(self):
        logger.info(f"Starting user application: {self.name}")

        broker_md = self.metadata.get("broker", {})
        root = broker_md.get("root", None)

        if not root:
            raise ValueError("no root broker provided, but required")

        if "|" in root:  # hostname|iface
            root_hostname, iface = root.split("|", 1)

            try:
                root_ip = self.extract_node_ip(root_hostname, iface)
            except ValueError as ex:
                raise ValueError(f"root broker not found in topology: {ex}") from ex
        else:  # ip[:port], port silently ignored
            root_ip, _ = utils.split_host_port(root)

        root_hostname = self.extract_node_hostname_for_ip(root_ip)

        if not root_hostname:
            raise ValueError(f"root broker not found in topology: {root}")

        if not self.is_booting(root_hostname):
            logger.error(f"root broker is marked do not boot: {root_hostname}")

        self.add_label(root_hostname, "group", "helics")
        self.add_label(root_hostname, "helics", "broker")

        # create the wait script to be injected into federates
        templates = utils.abs_path(__file__, "templates/")
        wait_file = self.helics_dir / "wait-broker.sh"
        with wait_file.open("w") as f:
            utils.mako_serve_template(
                "wait_broker.mako", templates, f, rootbroker_ip=root_ip
            )

        total_fed_count = 0

        # broker hosts --> ip:port --> ['fed_count', 'log_level']
        # hosts to create start scripts for, ip:port combos to create sub brokers for
        brokers = {}
        federates = self.extract_annotated_topology_nodes("helics/federate")

        for fed in federates:
            if not self.is_booting(fed.general.hostname):
                continue

            self.add_label(fed.general.hostname, "group", "helics")
            self.add_label(fed.general.hostname, "helics", "federate")
            configs = fed.annotations.get("helics/federate", [])

            # if the federate has the helics/federate annotation, add the inject to wait for the broker
            if configs and configs[0].get("broker-wait", True):
                dst = "/etc/phenix/startup/5-wait-broker.sh"
                self.add_inject(
                    hostname=fed.general.hostname,
                    inject={"src": str(wait_file), "dst": dst},
                )

            for config in configs:
                broker = config.get("broker", "127.0.0.1")
                count = config.get("fed-count", 1)
                level = config.get("log-level", "SUMMARY")

                total_fed_count += count

                if "|" in broker:  # hostname|iface
                    broker_hostname, iface = broker.split("|", 1)
                    try:
                        broker_ip = self.extract_node_ip(broker_hostname, iface)
                    except ValueError as ex:
                        raise ValueError(f"broker not found in topology: {ex}") from ex
                else:  # ip[:port]
                    broker_ip = broker

                if broker_ip == root_ip:
                    # not connecting to sub broker
                    continue

                if ":" not in broker_ip:
                    # default to port 24000 for sub broker
                    broker_ip += ":24000"

                hostname = self.extract_node_hostname_for_ip(broker_ip)

                if not hostname:
                    raise ValueError(f"node not found for broker at {broker}")

                if not self.is_booting(hostname):
                    logger.error(f"broker node is marked do not boot: {hostname}")

                self.add_label(hostname, "group", "helics")
                self.add_label(hostname, "helics", "broker")

                # keyed by the resolved ip:port, not the annotation's own spelling,
                # so every form of the same broker lands on one sub-broker
                fedinfo = brokers.setdefault(hostname, {}).setdefault(
                    broker_ip, [0, None]
                )
                fedinfo[0] += count

                # only overwrite the log level if it wasn't already set
                if fedinfo[1] is None:
                    fedinfo[1] = level

        log_dir = broker_md.get("log-dir", "/var/log")

        root_broker_config = {
            "name": root_hostname,
            "subs": 0,
            "feds": total_fed_count,
            "endpoint": root_ip,
            "log-level": broker_md.get("log-level", "summary"),
            "log-file": str(Path(log_dir) / "helics-root-broker.log"),
        }

        # per-host broker configs, initialized with root broker
        configs = {root_hostname: [root_broker_config]}

        for hostname, subs in brokers.items():
            # just in case hostname is root broker, which was initialized above
            broker_configs = configs.get(hostname, [])

            # individual sub brokers for host (there will usually just be one)
            for endpoint, fedinfo in subs.items():
                root_broker_config["subs"] += 1

                count = fedinfo[0]
                level = fedinfo[1]

                broker_configs.append(
                    {
                        "name": hostname,
                        "feds": count,
                        "parent": root_ip,
                        "endpoint": endpoint,
                        "log-level": level,
                        "log-file": str(Path(log_dir) / "helics-sub-broker.log"),
                    }
                )

            configs[hostname] = broker_configs

        def flag(key, default=False):
            return str(broker_md.get(key, default)).lower() == "true"

        flags = {
            "dynamic": flag("dynamic"),
            "disconnect": flag("disconnect-on-lost-connection", True),
        }

        for hostname, broker_configs in configs.items():
            utils.validate_hostname(hostname)
            start_file = utils.safe_join(self.helics_dir, f"{hostname}-broker.sh")

            with start_file.open("w") as f:
                utils.mako_serve_template(
                    "broker.mako", templates, f, configs=broker_configs, flags=flags
                )

            dst = "/etc/phenix/startup/90-helics-broker.sh"
            self.add_inject(
                hostname=hostname, inject={"src": str(start_file), "dst": dst}
            )
