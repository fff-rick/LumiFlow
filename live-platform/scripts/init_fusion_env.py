"""Create development credentials once; never rotate an existing installation."""
import os
from pathlib import Path
import secrets
import sys

SECRET_NAMES = (
    "FLUXFEED_JWT_SECRET", "FLUXFEED_INTERNAL_TOKEN",
    "FLUXFEED_MYSQL_ROOT_PASSWORD", "FLUXFEED_DATABASE_PASSWORD",
    "FLUXFEED_REDIS_PASSWORD", "ADMIN_PW",
    "MYSQL_ROOT_PASSWORD", "MYSQL_PASSWORD", "REDIS_PASSWORD",
    "RABBITMQ_PASSWORD", "JWT_SECRET", "INTERNAL_TOKEN", "GRAFANA_ADMIN_PASSWORD",
)


def initialize(path: Path) -> bool:
    template = Path(__file__).resolve().parents[2] / ".env.example"
    values = {name: secrets.token_hex(32) for name in SECRET_NAMES}
    content = ""
    for line in template.read_text().splitlines():
        name = line.split("=", 1)[0]
        content += (f"{name}={values[name]}" if name in values else line) + "\n"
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
