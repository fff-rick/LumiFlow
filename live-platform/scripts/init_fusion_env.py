"""Create development credentials once; never rotate an existing installation."""
import os
from pathlib import Path
import secrets
import sys


def initialize(path: Path) -> bool:
    values = {name: secrets.token_hex(32) for name in (
        "FLUXFEED_JWT_SECRET", "FLUXFEED_INTERNAL_TOKEN",
        "FLUXFEED_MYSQL_ROOT_PASSWORD", "FLUXFEED_DATABASE_PASSWORD",
        "FLUXFEED_REDIS_PASSWORD", "ADMIN_PW",
    )}
    content = "# Local development only. Do not commit or share.\nADMIN=admin@lumiflow.test\n"
    content += "".join(f"{name}={value}\n" for name, value in values.items())
    try:
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    except FileExistsError:
        return False
    with os.fdopen(fd, "w") as output:
        output.write(content)
    return True


if __name__ == "__main__":
    path = Path(sys.argv[1])
    created = initialize(path)
    print(f"{'Created' if created else 'Kept existing'} {path}; secret values were not printed.")
