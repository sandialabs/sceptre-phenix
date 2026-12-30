# Tutorial: Using the Example Applications

This tutorial walks you through running, modifying, and testing the features of the Go example application and of a Python app.

## Prerequisites

* **Go**: Version 1.24+ (for the Go example)
* **Python**: Version 3.12+ (for the Python app). On Debian/Ubuntu, ensure `python3-venv` is installed.
* **Make**: To run the automated build targets.

## 1. Setup

First, create a dummy input file. phēnix apps expect the experiment configuration via `STDIN`.
> **Note**: The `make run-*` commands used below generate this input automatically, but creating this file is useful for manual testing.

```bash
echo '{"apiVersion": "phenix.sandia.gov/v1", "kind": "Experiment", "spec": {"experimentName": "tutorial-exp", "baseDir": "/tmp/tutorial", "scenario": {"apps": [{"name": "example", "hosts": []}]}}}' > input.json
```

## 2. Running a Python App

The [`protonuke`](../src/python/phenix_apps/apps/protonuke) app is a small official app that uses the `phenix_apps` library. For each of its hosts, it writes a settings file and adds that file to the injections of the node.

1. **Install the Apps**:

    ```bash
    python3.12 -m venv .venv
    . .venv/bin/activate
    make -C src/python install-dev
    ```

   An app outside this repository can depend on the library with this requirement:

    ```text
    phenix-apps @ git+https://github.com/sandialabs/sceptre-phenix.git#subdirectory=src/python
    ```

2. **Create the Input**:
   The app needs a node in the topology and a host with its settings. It writes to the `startup` directory of the experiment.

    ```bash
    mkdir -p /tmp/tutorial/startup
    echo '{"apiVersion": "phenix.sandia.gov/v1", "kind": "Experiment", "spec": {"experimentName": "tutorial-exp", "baseDir": "/tmp/tutorial", "topology": {"nodes": [{"type": "VirtualMachine", "general": {"hostname": "client"}, "hardware": {"os_type": "linux"}}]}, "scenario": {"apps": [{"name": "protonuke", "hosts": [{"hostname": "client", "metadata": {"args": "-http 192.168.1.254"}}]}]}}}' > protonuke.json
    ```

3. **Run the App**:
   We will simulate the `pre-start` stage.

    ```bash
    PHENIX_LOG_FILE=stderr phenix-app-protonuke pre-start < protonuke.json
    ```

4. **Observe Output**:
    * **STDOUT**: You should see the JSON configuration printed back, with an `injections` entry in the `client` node.
    * **STDERR**: You should see two JSON log lines, for the start and the end of the app.
    * **File**: `/tmp/tutorial/startup/client-protonuke` contains `PROTONUKE_ARGS="-http 192.168.1.254"`.
    * **Note**: The app only works in the `pre-start` stage. In another stage, such as `running`, the output JSON is identical to the input.

5. **Test an Error**:
   Remove the directory that the app writes to, and run the app again.

    ```bash
    rm -r /tmp/tutorial/startup
    PHENIX_LOG_FILE=stderr phenix-app-protonuke pre-start < protonuke.json
    ```

   **Result**: Instead of a messy Python traceback, you will see structured JSON logs on `stderr` with `"level": "ERROR"`, and the app exits with code 1. This ensures phēnix can parse the error.

6. **Run the Tests**:

    ```bash
    cd src/python
    pytest phenix_apps/apps/protonuke
    cd ../..
    ```

## 3. Running the Go Example

The Go example demonstrates how to use the core `phenix` packages without external frameworks.

1. **Build and Run the App**:

    ```bash
    make -C examples run-go
    ```

2. **Observe Output**:
   Similar to the Python app, `STDOUT` contains the experiment JSON, and `STDERR` contains structured logs.
    * **Note**: Unlike the Python app, the Go app logic modifies the experiment during the `running` stage. You should see `"example-go-processed": "true"` in the `metadata.annotations` of the output JSON.

3. **Dynamic Log Levels**:
   By default, the app runs at `INFO` level. Let's enable `DEBUG` logs using the standard environment variable.

    ```bash
    export PHENIX_LOG_LEVEL=DEBUG
    make -C examples run-go
    ```

   **Result**: You will see an extra log line on `stderr`:

    ```json
    {"time":"...","level":"DEBUG","msg":"detailed debug info","iteration":1,"status":"active"}
    ```

## 4. Modifying the App

Let's modify the Go app to add a new log message.

1. Open `examples/go/main.go`.

2. Find the `running` case in the `executeStage` function.

3. Add a new log line:

    ```go
    logger.Info("Hello from the tutorial!", "user", os.Getenv("USER"))
    ```

4. Rebuild and run it again (the `run-go` target automatically rebuilds the binary):

    ```bash
    make -C examples run-go
    ```

5. You should see your new structured log message appear in the output!
