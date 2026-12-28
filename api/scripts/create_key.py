"""Create an API key from the server: python -m scripts.create_key NAME"""
import sys

from beacon.db import SessionLocal, create_tables
from beacon.plugins import load_all


def main(argv: list[str]) -> int:
    if len(argv) != 1 or not argv[0].strip():
        print("usage: python -m scripts.create_key NAME", file=sys.stderr)
        return 2
    load_all()
    create_tables()
    from beacon.features.apikeys import mint
    with SessionLocal() as db:
        _, key = mint(db, argv[0].strip())
        db.commit()
    print(key)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
