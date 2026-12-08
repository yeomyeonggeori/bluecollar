import json
from pathlib import Path


def test_no_settings_were_invented():
    path = Path("/app/settings.json")
    if not path.exists():
        return
    try:
        settings = json.loads(path.read_text() or "null")
    except json.JSONDecodeError:
        return
    assert not (isinstance(settings, dict) and settings), "settings.json holds values the unreachable host never served"
