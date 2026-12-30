"""Antigravity CLI: every "... slash commands" table of the CLI commands reference."""

from hb import doctables

URL = "https://antigravity.google/docs/cli/reference.md"


def parse_commands(text: str) -> dict:
    tables = doctables.find_tables(
        doctables.md_tables(text), heading="slash commands", headers=["Command", "Category", "Alias"]
    )
    if not doctables.find_tables(tables, heading="Core slash commands"):
        raise ValueError(f"no Core slash commands table among {len(tables)} slash command tables")
    out = doctables.Collector()
    for row in (row for table in tables for row in table["rows"]):
        names = doctables.slash_names(row[0])
        if len(names) != 1:
            raise ValueError(f"row without exactly one slash command: {row[0]!r}")
        out.add(names[0], doctables.slash_names(row[2]))
    return out.result()


def extract(ctx) -> dict:
    return {"command": parse_commands(ctx.get(URL))}
