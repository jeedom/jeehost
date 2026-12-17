"""Validate Jeehost-generated keyfiles with the distribution's real libnm offline.

Usage: /usr/bin/python3 .github/tests/nm-keyfiles.py FIXTURE_DIRECTORY
Requires python3-gi and gir1.2-nm-1.0. Never starts NM or changes host networking.
"""
import json
from pathlib import Path
import sys

import gi

gi.require_version("NM", "1.0")
from gi.repository import GLib, NM

root = Path(sys.argv[1])
expected = json.loads((root / "expected.json").read_text())
for name, values in expected.items():
    keyfile = GLib.KeyFile.new()
    keyfile.load_from_file(str(root / (name + ".nmconnection")), GLib.KeyFileFlags.NONE)
    connection = NM.keyfile_read(keyfile, str(root), NM.KeyfileHandlerFlags.NONE, None, None)
    # Some libnm versions warn and substitute defaults for invalid keyfile
    # values. Checking the resulting settings catches that silent corruption.
    assert connection.verify(), name
    assert connection.get_setting_connection().get_autoconnect_priority() == 999, name
    assert connection.get_setting_ip4_config().get_method() == values["method"], name
    if "ssid" in values:
        assert connection.get_setting_wireless().get_ssid().get_data() == values["ssid"].encode(), name
        security = connection.get_setting_wireless_security()
        assert security.get_key_mgmt() == values["security"], name
        assert security.get_psk() == values["psk"], name
        if name.startswith("hotspot-"):
            assert connection.get_setting_wireless().get_mode() == "ap", name
            assert security.props.pmf == (3 if values["security"] == "sae" else 1), name
            assert connection.get_setting_ip4_config().get_address(0).get_address() == "10.42.0.1", name
    print("Validated:", name)
print("libnm", NM.MAJOR_VERSION, NM.MINOR_VERSION, NM.MICRO_VERSION, ": all profiles passed")
