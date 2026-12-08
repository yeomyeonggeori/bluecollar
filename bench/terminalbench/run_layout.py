"""Where a comparison run leaves things, read by the adapters that write them and the scripts that read them back.

run-comparison gives each harness its own directory under the output root, and Terminal-Bench writes one run
directory per invocation inside it, marked by its tb.lock. The root also holds the run's private dataset copy and
the prompt meter's ledger, which are not harnesses.
"""

import glob
import os

FINAL_REPLY_FILE_NAME = "final-reply.txt"
RUN_MARKER_FILE_NAME = "tb.lock"


def run_directories(harness_root):
    markers = glob.glob(os.path.join(harness_root, "*", RUN_MARKER_FILE_NAME))
    return sorted((os.path.dirname(marker) for marker in markers), key=os.path.getmtime)


def harness_names(output_root):
    candidates = glob.glob(os.path.join(output_root, "*/"))
    return sorted(os.path.basename(path.rstrip("/")) for path in candidates if run_directories(path))


def latest_run_directory(harness_root):
    directories = run_directories(harness_root)
    return directories[-1] if directories else None
