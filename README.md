# pipefall 0.4.1, the plugin

Pipefall keeps Claude Code work going when a context runs out.
It gives each new subagent its predecessor's transcript, and puts a session's own record back after it compacts.
This branch is its plugin as Claude Code installs it, with its binaries.
What it does and how to use it: https://github.com/elijahmontenegro/pipefall.

To install it, in Claude Code:

```
/plugin marketplace add elijahmontenegro/pipefall#plugin
/plugin install pipefall@pipefall
```

Each release replaces this branch with one commit, and nothing here is written by hand.
This is release 0.4.1, built from commit `4faf310de6cf467cf2092c3a79dc058cdfa045d9`.
The binaries' checksums, as the release's signed index, `RELEASES`, lists them:

    6249900f82a80d4483b3c7561798daeba5ea445a6e7bbcbed9162ff42e93c45b  pipefall-darwin-amd64
    6a944cfa451e70a92c8df251287d8778b4bc49aac7fb6ba6f6c878f3275bce45  pipefall-darwin-arm64
    f170cd74e1d12a57c89722d748aca4107e65ce35b5acf1ba534e2ef26c47f830  pipefall-linux-amd64
    08ac97336e9141aeee0b9a5cd56cd23a4800008c9d34379953992f6eb6bc1ab3  pipefall-linux-arm64
    21cf4dbbf0582bd49326ffce6c31602523451d2642b31462d7653cfb1e5b9299  pipefall-windows-arm64.exe
    8f810357bb0b4d6bb5b3b3187c1f7fe0113b29faf26c7dfb9d12a98525137310  pipefall.exe
