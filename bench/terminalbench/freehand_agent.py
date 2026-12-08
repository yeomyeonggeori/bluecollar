"""Terminal-Bench agent that runs Freehand (github.com/microsoft/FreeHand), so it can be measured on the same row.

Freehand's own benchmark adapter targets Harbor. This one does what that adapter does on Terminal-Bench's
interface: copy Freehand's standard-library runtime into the task container with its prompt, a config and the
task, run src/run.sh there, and read .state/meta.json back. The fixed settings are the Harbor adapter's own:
one JSON response per request, no prompt_cache_key, the key from the environment.
"""

import json
import os
import shlex
import shutil
import subprocess
import tempfile
import time
from pathlib import Path

from terminal_bench.agents.base_agent import AgentResult, BaseAgent
from terminal_bench.agents.failure_mode import FailureMode
from terminal_bench.terminal.tmux_session import TmuxSession

from bench.terminalbench.run_layout import FINAL_REPLY_FILE_NAME

SESSION_ROOT = "/tmp/.freehand/session"
ENVIRONMENT_NOTE = "<environment>\ncwd: {workdir} (the task's container; you are {user})\n</environment>\n\n"


class FreehandAgent(BaseAgent):
    def __init__(self, model_name: str | None = None, **kwargs):
        super().__init__(**kwargs)
        self._model_name = model_name or os.environ["FREEHAND_MODEL"]
        self._package_path = Path(os.environ["FREEHAND_PACKAGE"])
        self._base_url = os.environ["FREEHAND_BASE_URL"]
        self._timeout_second = int(os.environ.get("FREEHAND_TIMEOUT_SECOND", "3600"))

    @staticmethod
    def name() -> str:
        return "freehand"

    def perform_task(self, instruction: str, session: TmuxSession, logging_dir: Path | None = None) -> AgentResult:
        container = session.container.name
        workdir = self._exec(container, "pwd").stdout.strip() or "/app"
        user = self._exec(container, "id -un 2>/dev/null || id -u").stdout.strip() or "root"
        self._ensure_python(container)
        self._install(container, instruction, workdir, user)
        started = time.monotonic()
        completed = subprocess.run(
            ["docker", "exec", "-i", "-w", SESSION_ROOT,
             "-e", f"FREEHAND_SESSION={SESSION_ROOT}", "-e", "FREEHAND_API_KEY",
             container, "bash", f"{SESSION_ROOT}/src/run.sh"],
            env={**os.environ, "FREEHAND_API_KEY": os.environ.get("FREEHAND_API_KEY", "")},
            capture_output=True, text=True, errors="replace", timeout=self._timeout_second + 60,
        )
        meta = self._collect(container, logging_dir, round((time.monotonic() - started) * 1000))
        is_done = completed.returncode == 0 and meta.get("status") == "done"
        return AgentResult(
            total_input_tokens=int(meta.get("input_tokens") or 0),
            total_output_tokens=int(meta.get("output_tokens") or 0),
            failure_mode=FailureMode.NONE if is_done else FailureMode.UNKNOWN_AGENT_ERROR,
        )

    @staticmethod
    def _exec(container: str, command: str) -> subprocess.CompletedProcess:
        return subprocess.run(["docker", "exec", container, "sh", "-c", command],
                              capture_output=True, text=True, errors="replace")

    def _ensure_python(self, container: str) -> None:
        if self._exec(container, "command -v python3").returncode == 0:
            return
        self._exec(container, "export DEBIAN_FRONTEND=noninteractive; (apt-get update -qq && apt-get install -y -qq "
                              "--no-install-recommends python3) || apk add --no-cache python3")

    def _config(self, workdir: str) -> dict:
        defaults_path = self._package_path / "runtime" / "agent.py"
        import importlib.util
        spec = importlib.util.spec_from_file_location("freehand_runtime_defaults", defaults_path)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        configuration = json.loads(json.dumps(module.DEFAULT_CONFIG))
        configuration.update(
            model=self._model_name, provider="openai-chat", api_base=self._base_url, api_key_env="FREEHAND_API_KEY",
            auth="api_key", stream=False, prompt_cache_key=False, workdir=workdir,
            pricing_per_token={"input": 1e-5, "cached_input": 1e-6, "output": 5e-5},
        )
        return configuration

    def _install(self, container: str, instruction: str, workdir: str, user: str) -> None:
        with tempfile.TemporaryDirectory() as temporary:
            staged = Path(temporary) / "session"
            shutil.copytree(self._package_path / "runtime", staged / "src",
                            ignore=shutil.ignore_patterns("__pycache__", "*.pyc"))
            shutil.copy2(self._package_path / "prompt.md", staged / "prompt.md")
            (staged / "config.json").write_text(json.dumps(self._config(workdir), indent=1) + "\n")
            (staged / "task.md").write_text(ENVIRONMENT_NOTE.format(workdir=workdir, user=user) + instruction.strip() + "\n")
            (staged / "log").mkdir()
            (staged / ".state").mkdir()
            self._exec(container, f"mkdir -p {shlex.quote(os.path.dirname(SESSION_ROOT))}")
            subprocess.run(["docker", "cp", str(staged), f"{container}:{SESSION_ROOT}"], check=True,
                           capture_output=True)
        self._exec(container, f"chmod -R a+rwX {shlex.quote(SESSION_ROOT)}")

    def _collect(self, container: str, logging_dir: Path | None, wall_clock_ms: int) -> dict:
        meta_text = self._exec(container, f"cat {SESSION_ROOT}/.state/meta.json 2>/dev/null").stdout
        meta = json.loads(meta_text) if meta_text.strip() else {}
        if logging_dir is None:
            return meta
        logging_dir.mkdir(parents=True, exist_ok=True)
        subprocess.run(["docker", "cp", f"{container}:{SESSION_ROOT}", str(logging_dir / "freehand-session")],
                       capture_output=True)
        final_reply = self._exec(container, f"cat {SESSION_ROOT}/log/result.md 2>/dev/null").stdout
        (logging_dir / FINAL_REPLY_FILE_NAME).write_text(final_reply)
        (logging_dir / "freehand-metrics.json").write_text(json.dumps({"wallClockMs": wall_clock_ms, **meta}, indent=2))
        return meta
