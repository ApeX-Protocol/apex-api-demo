# -*- coding: utf-8 -*-

import platform

try:
    from simplejson.errors import JSONDecodeError
except ImportError:
    from json.decoder import JSONDecodeError

# Versioning.
VERSION = '1.0.0'

def get_os_specific_module():
    """Return os-specific zklink_sdk module"""
    system = platform.system().lower()
    machine = platform.machine().lower()
    if system == 'darwin':
        if machine == 'x86_64':
            from apexomni.x86 import zklink_sdk as os_specific
        elif machine == 'arm64':
            from apexomni.arm import zklink_sdk as os_specific
    elif system == 'linux':
        if machine == 'x86_64':
            from apexomni.pc.linux_x86 import zklink_sdk as os_specific
        elif machine == 'arm64':
            from apexomni.pc.linux_arm import zklink_sdk as os_specific
    elif system == 'windows':
        from apexomni.pc import zklink_sdk as os_specific
    else:
        raise RuntimeError(f"Unsupported system: {system}")

    return os_specific

# Export public interface
zklink_sdk = get_os_specific_module()
__all__ = ['zklink_sdk']
