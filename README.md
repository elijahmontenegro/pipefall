# pipefall 0.8.0, the plugin

Pipefall keeps Claude Code work going when a context runs out.
It gives each new subagent its predecessors' transcript, and puts a session's or subagent's own record back after it compacts.
This branch is its plugin as Claude Code installs it, with its binaries.
What it does and how to use it: https://github.com/elijahmontenegro/pipefall.

To install it, in Claude Code:

```
/plugin marketplace add elijahmontenegro/pipefall#plugin
/plugin install pipefall@pipefall
```

Each release replaces this branch with one commit, and nothing here is written by hand.
This is release 0.8.0, built from commit `80a64d4b195359c0a1c4a5c75a08d9f798c53da2`.
The binaries' checksums, as the release's signed index, `RELEASES`, lists them:

    7888b0523af192eb45ed831b469519ddb2462e607dccc676e96632d53c47393b  pipefall-darwin-amd64
    1a8d9c1b9b4baf5c7d0d239cb8f2135cda5265f8a8be804d03c0b3e1ee4024ce  pipefall-darwin-arm64
    91b608114823562a65c3d7b4cd41c7462fff4b031a77081c20d737e039cb8dcc  pipefall-linux-amd64
    0078ac6d6949f919e0925561bf4641b3395858975ff3ff71732c42a30f967657  pipefall-linux-arm64
    1ddf1e72ff6ff489121131f3cb71bb000f1a79d4910b4d39aaaefca9c3a8e1f5  pipefall-windows-arm64.exe
    3c14e50ed9546b63dd8b46c6560c74e943fbf962368a8685364786565c3789f7  pipefall.exe
