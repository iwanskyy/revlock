"""{{name}}: counts the words in text files. Replace it with what you need."""
import argparse
import pathlib
import sys


def words(text: str) -> int:
    return len(text.split())


def main(args=None) -> int:
    p = argparse.ArgumentParser(description="Count the words in text files.")
    p.add_argument("file", nargs="+", type=pathlib.Path)
    for f in p.parse_args(args).file:
        try:
            print(words(f.read_text(encoding="utf-8")), f)
        except OSError as e:
            print(f"{f}: {e.strerror}", file=sys.stderr)
            return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
