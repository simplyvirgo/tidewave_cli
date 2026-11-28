# Installing the tidewave_cli skill for Codex

Codex discovers skills in `~/.agents/skills`, which other harnesses can share. Link the skill from your tidewave_cli checkout so it stays in sync with the repo.

## Install

```bash
mkdir -p ~/.agents/skills
ln -sfn /path/to/tidewave_cli/skills/tidewave-cli-usage ~/.agents/skills/tidewave-cli-usage
```

The skill calls the `tidewave_cli` binary, so build it in the checkout (`go build -o tidewave_cli`) and put it on your `PATH`, for example `ln -s /path/to/tidewave_cli/tidewave_cli ~/.local/bin/tidewave_cli`.

Restart Codex to refresh skill discovery.

## Verify

```bash
ls -la ~/.agents/skills/tidewave-cli-usage
```

You should see a symlink pointing to the checkout's `skills/tidewave-cli-usage`.

## Updating

Pull the checkout and rebuild the binary; the skill updates through the symlink.

```bash
cd /path/to/tidewave_cli && git pull && go build -o tidewave_cli
```

## Uninstall

```bash
rm ~/.agents/skills/tidewave-cli-usage
```
