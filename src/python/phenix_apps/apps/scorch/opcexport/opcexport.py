import json
import time
from ipaddress import IPv4Address
from pathlib import Path
from xml.etree import ElementTree as ET

from pydantic import BaseModel, ConfigDict, Field, field_validator

from phenix_apps.apps.scorch import ComponentBase
from phenix_apps.apps.scorch.app import Hostname
from phenix_apps.common import utils
from phenix_apps.common.logger import logger

# fetch-assets.sh downloads these files, and install-python-opc.ps1 names them
VM_FILES = ("python-3.8.9-amd64.exe", "opc_pip_packages.zip")


def check_vm_files(folder: Path) -> None:
    """Raise FileNotFoundError when folder lacks a file that the OPC VM needs."""
    missing = [name for name in VM_FILES if not (folder / name).is_file()]
    if missing:
        raise FileNotFoundError(
            f"{' and '.join(missing)} not found in {folder}. The phenix image has "
            f"these files. For another install, run 'bash {folder / 'fetch-assets.sh'}'"
        )


class OpcexportMetadata(BaseModel):
    """Metadata for the opcexport component; see README.md for each field."""

    model_config = ConfigDict(extra="allow")

    opc_hostname: Hostname
    elastic_ip: IPv4Address = IPv4Address("172.16.0.254")
    elastic_port: int = Field(default=9200, ge=1, le=65535, strict=True)

    @field_validator("elastic_ip", mode="before")
    @classmethod
    def _parse_ip(cls, value):
        # strict mode refuses the YAML string for IPv4Address; parse it here
        return IPv4Address(value) if isinstance(value, str) else value


class OPCExport(ComponentBase):
    metadata_model = OpcexportMetadata
    config: OpcexportMetadata

    def __init__(self):
        ComponentBase.__init__(self, "opcexport")
        self.execute_stage()

    def configure(self):
        logger.info(f"Configuring user component: {self.name}")

        host = self.config.opc_hostname

        check_vm_files(Path(__file__).parent)

        # this will copy all files from opcexport into C:/opcexport/
        # Faster and simpler than copying individual files
        # The few unnecessary .py files that get copied don't matter
        logger.info(f"Copying opcexport files to '/opcexport' folder on host '{host}'")
        utils.mm_send(self.mm, host, utils.abs_path(__file__), "/opcexport")

        # get opc config file
        logger.info("Looking for OPC XML config file")
        opc_config_file = self.exp_dir / "sceptre" / host / "opc.xml"
        try:
            asset_dir = next(
                app
                for app in self.experiment.spec.scenario.apps
                if app["name"] == "sceptre"
            )["assetDir"]
            override_file = Path(asset_dir) / "injects" / "override" / f"{host}_opc.xml"
            if override_file.is_file():
                logger.info(
                    f"Using override for OPC variables file from {override_file}"
                )
                opc_config_file = override_file
        except KeyError:
            logger.info(
                "WARNING: 'assetDir' not defined for sceptre app or sceptre app not present, skipping the check for a OPC override file"
            )

        # Generate OPC variables JSON from the source config XML
        opc_json = self.create_opc_variables(opc_config_file)

        # Output path for the JSON
        e_dir = self.exp_dir / "opcexport"
        if not e_dir.exists():
            e_dir.mkdir()
        opc_variables_file = e_dir / "opc_variables.json"
        logger.info(f"Creating opc_variables file: {opc_variables_file}")

        # write variables to json
        with opc_variables_file.open("w") as f:
            json.dump(opc_json, f)

        # Use miniccc to inject opc variables file
        logger.info(f"Copying opc_variables.json to host '{host}'")
        utils.mm_send(
            self.mm, host, str(opc_variables_file), "opcexport/opc_variables.json"
        )

        # install stuff
        logger.info("Running install script install-python-opc.ps1")
        utils.mm_exec_wait(
            self.mm, host, "powershell.exe -File C:/opcexport/install-python-opc.ps1"
        )

        # This is a bit of a dirty hack to auto-add the route out of the tap
        elastic_ip = str(self.config.elastic_ip)
        if elastic_ip != "172.16.0.254":
            logger.info("configuring route")

            tap_ip = ""
            if self.extract_app("tap"):
                tap = self.extract_app("tap").metadata.taps[0]
                tap_ip = tap.ip.split("/")[0]
            elif self.extract_app("mgmt_tap"):
                tap_ip = "172.16.111.1"
            else:
                logger.error(
                    "no tap app defined and a non-default elastic IP, your mileage may vary"
                )

            # determine target network, assume /24 subnet
            target_subnet = ".".join(elastic_ip.split(".")[:-1]) + ".0"
            if tap_ip:  # only configure if one of the tap apps was found
                logger.info(f"Adding route to {target_subnet} via {tap_ip}")
                utils.mm_exec_wait(
                    self.mm,
                    host,
                    f"route add {target_subnet} MASK 255.255.255.0 {tap_ip}",
                )

        # verify elasticsearch server is pingable
        # Unfortunately, Test-Connection on Windows 7 isn't very capable and
        # can't be used to check TCP ports, just ICMP pings.
        logger.info(f"checking if elastic server is reachable at {elastic_ip}")
        self.run_and_check_command(
            host,
            f'''powershell.exe -Command "Test-Connection -ComputerName {elastic_ip} -Count 1 -Quiet"''',
            timeout=10.0,
        )
        # TODO: use miniccc connection testing to test TCP 9200
        #   "mm cc test-conn tcp 10.1.2.15 9200 wait 10s"
        #   self.mm.cc_test_conn_wait()
        # elastic_port = self.metadata.get('elastic_port', '9200')
        # self.mm.cc_test_conn_wait("tcp", elastic_ip, elastic_port, "10s")

        logger.info(f"Configured user component: {self.name}")

    def start(self):
        logger.info(f"Starting user component: {self.name}")

        host = self.config.opc_hostname
        elastic_ip = str(self.config.elastic_ip)
        elastic_port = self.config.elastic_port

        # start dirty elastic
        # open in new powershell window so that it will run in background and scorch can return
        logger.info(
            f"Starting scada_to_elastic.py (host={host}, elastic_ip={elastic_ip}, elastic_port={elastic_port})"
        )

        # after python is installed, the PATH variable is updated, but miniccc.exe doesn't pickup the change
        # because the process is still running. Therefore, absolute paths are needed.
        self.mm.cc_filter(f"name={host}")
        self.mm.cc_background_once(
            f"C:/Progra~1/Python38/python.exe C:/opcexport/scada_to_elastic.py -u opc.tcp://{host}:4840 -f /opcexport/opc_variables.json -e {elastic_ip}:{elastic_port}"
        )
        self.mm.clear_cc_filter()

        # Verify process is still running and didn't error out
        # Hopefully, there are no other python processes running
        # 10 seconds should be enough for OPC and Elastic to time out
        logger.info("Waiting 10 seconds then checking if python.exe is still running")
        time.sleep(10.0)
        running = False
        for _ in range(3):
            logger.info("Checking if python is running...")
            if self.check_process_running(host, "python.exe", os_type="windows"):
                logger.info("Python is running!")
                running = True
                break
            time.sleep(5.0)

        if not running:
            raise RuntimeError("scada_to_elastic.py is not running!")

        logger.info(f"Started user component: {self.name}")

    def stop(self):
        logger.info(f"Stopping user component: {self.name}")

        host = self.config.opc_hostname

        # Stop dirty elastic
        # TODO: find a better way to do this that doesn't kill all pythons
        logger.info(f"Killing all 'python.exe' processes (host={host})")
        utils.mm_kill_process(
            self.mm, cc_filter=f"name={host}", process="python.exe", os_type="windows"
        )

        # save log file
        logger.info("Collecting log file for scada_to_elastic.py")
        self.recv_file(host, "/opcexport/scada_to_elastic.log")
        logger.info("Deleting log file")
        utils.mm_delete_file(self.mm, f"name={host}", "/opcexport/scada_to_elastic.log")

        # TODO: validate that data made it into Elasticsearch

        logger.info(f"Stopped user component: {self.name}")

    def cleanup(self):
        logger.info(f"Cleaning up user component: {self.name}")

        host = self.config.opc_hostname
        elastic_ip = str(self.config.elastic_ip)
        elastic_port = self.config.elastic_port

        # delete data from elastic
        logger.info(
            f"Running delete_scada_to_elastic.py (host={host}, elastic_ip={elastic_ip}, elastic_port={elastic_port})"
        )
        utils.mm_exec_wait(
            self.mm,
            host,
            f"C:/Progra~1/Python38/python.exe C:/opcexport/delete_scada_to_elastic.py -e {elastic_ip}:{elastic_port}",
        )

        logger.info(f"Cleaned up user component: {self.name}")

    def create_opc_variables(self, opc_config_file: Path) -> dict:
        logger.info(f"Generating OPC variables from: {opc_config_file}")
        opc_json = {}

        # TODO: support for other OPC servers

        # parse opc xml config file to get channel, device and tag names
        opc_xml_tree = ET.parse(opc_config_file)
        root = opc_xml_tree.getroot()
        for elem in root.iter("{http://www.kepware.com/schemas/servermain}Channel"):
            channel_name = elem.find(
                "{http://www.kepware.com/schemas/servermain}Name"
            ).text
            device_list = elem.find(
                "{http://www.kepware.com/schemas/servermain}DeviceList"
            ).findall("{http://www.kepware.com/schemas/servermain}Device")
            for device in device_list:
                device_name = device.find(
                    "{http://www.kepware.com/schemas/servermain}Name"
                ).text
                device_tag_list = []
                tag_list = device.find(
                    "{http://www.kepware.com/schemas/servermain}TagList"
                ).findall("{http://www.kepware.com/schemas/servermain}Tag")
                for tag in tag_list:
                    tag_name = tag.find(
                        "{http://www.kepware.com/schemas/servermain}Name"
                    ).text
                    device_tag_list.append(f"2:{tag_name}")
                opc_json[f"2:{channel_name}.{device_name}"] = device_tag_list

        return opc_json


def main():
    OPCExport()


if __name__ == "__main__":
    main()
