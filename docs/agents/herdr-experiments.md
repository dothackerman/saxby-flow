# herdr experiments

`hc` talks to whichever herdr core its environment names. The inherited environment names the maintainer's live herdr, where every terminal is real work. Run each experiment in a **sandbox**: a new herdr session with its own scratch folders, proven new before any other command reaches it.

`hc --skill`, `hc --help` and `hc <command> --help` only print text; run them anywhere.

## Run an experiment

1. **Build the sandbox.** Create a wrapper that strips the inherited herdr environment, the same way `hcEnvironment` in `cmd/sxf/fakehc_test.go` does, and runs `hc` in the sandbox:

   ```sh
   dir=$(mktemp -d) && cat > "$dir/hc-sandbox" <<EOF
   #!/bin/sh
   for name in \$(env | cut -d= -f1 | grep -E '^(CLAUDE|HC_|HERDR)|^XDG_.*_HOME\$'); do unset "\$name"; done
   export HC_SESSION=sxfprobe-$$ XDG_DATA_HOME=$dir/data XDG_CONFIG_HOME=$dir/config XDG_STATE_HOME=$dir/state XDG_CACHE_HOME=$dir/cache
   cd $dir && exec hc "\$@"
   EOF
   chmod +x "$dir/hc-sandbox" && echo "$dir"
   ```

   Done when you have the printed folder path. From here on, every `hc` call of the experiment is `<folder>/hc-sandbox ...`.

2. **Prove the sandbox is new.** Run `hc-sandbox ls --all --json`, then `hc-sandbox server status --json`. Done when `ls` lists no terminal and the status shows `live` 0, `finished` 0, no `holders` and `uptime_ms` under 30000: a core started by your `ls`. Any other answer means the calls reached a core that already existed, possibly the live one. Then run nothing more through the wrapper, delete the folder and report what you saw.

3. **Experiment** through the wrapper only. The wrapper runs from the scratch folder, so programs started without `--cwd` work there.

   Do not run `claude` in the sandbox without first setting `XDG_DATA_HOME` back for it. The sandbox moves `XDG_DATA_HOME`, and `claude` then re-points the global `claude` launcher into the scratch folder, which breaks when you delete the folder.

   To end terminals as a restart of the machine does (reason `stopped_by_restart`), kill the processes that `hc-sandbox server status --json` names as `pid` and `holders` with `kill -9`. `server stop` ends them with reason `server_stop`.

4. **End the sandbox.** Run `hc-sandbox server stop`, then delete the folder by its literal path. Done when `server stop` exits 0 and the folder is gone. Stop only a core that passed step 2.

## In Go tests

`startRealHC` in `cmd/sxf/fakehc_test.go` builds the same sandbox and runs the same check of step 2; tests reach the real `hc` only through it. To record new `hc` answers or check the fake against `hc`, run the commands in the Consequences of `docs/adr/0002-tests-reach-hc-only-through-recorded-answers.md`.
