"""Release numbering and manifest consistency."""

import json

import pytest

from scripts.release import next_version, set_version


@pytest.mark.parametrize(
    ("tags", "bump", "expected"),
    [
        ([], "beta", "0.1.0-beta.1"),
        (["0.1.0-beta.10", "0.1.0-beta.2"], "beta", "0.1.0-beta.11"),
        (["0.1.0-beta.2"], "minor", "0.1.0"),
        (["0.1.0", "0.1.0-beta.2"], "beta", "0.2.0-beta.1"),
        (["0.10.3", "0.9.9", "preview"], "patch", "0.10.4"),
        (["0.10.3"], "minor", "0.11.0"),
        (["0.10.3"], "major", "1.0.0"),
    ],
)
def test_numbering(tags, bump, expected):
    assert next_version(tags, bump) == expected


def test_no_downgrade():
    with pytest.raises(ValueError):
        next_version(["0.1.0", "0.2.0-beta.1"], "patch")


def test_manifest(tmp_path):
    path = tmp_path / "manifest.json"
    path.write_text('{"domain": "moha", "version": "0.1.0"}')
    set_version(path, "0.1.0-beta.1")
    assert json.loads(path.read_text()) == {"domain": "moha", "version": "0.1.0-beta.1"}
    with pytest.raises(ValueError):
        set_version(path, "invalid")
