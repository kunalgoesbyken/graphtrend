# graphtrend

Shows how a repo's [Graphify](https://graphify.com) graph changed over the last N commits, and marks which changes are just noise.

![graphtrend running](demo.gif)

Replay of a real run with the waiting time cut. [Video with pause](demo.mp4).

It is a working take on Graphify issue [#3182](https://github.com/Graphify-Labs/graphify/issues/3182), "Graph health trend over time". An independent project, not made by Graphify.

```
go build -o graphtrend .
graphtrend -repo path/to/repo -graphify path/to/graphify -n 8
```

No LLM and no API key. It works in a temporary clone, so your repo is not touched.

## Result

[canopen-python/canopen](https://github.com/canopen-python/canopen), last 8 commits, Graphify 0.9.140:

```
commit   nodes       edges       comms     cohesion        churn n/e  top god nodes
3b57fed  1229        2184        91        0.227                      TestEDS 43, ODVariable 38, Network 34
14b3336  1250 (+21)  2203 (+19)  95 (~)    0.236 (~)       31/49      TestEDS 43, ODVariable 38, Network 34
54e9a1b  1250 (0)    2203 (0)    95 (0)    0.236 (0)       4/4        TestEDS 43, ODVariable 38, Network 34
29a1b93  1256 (+6)   2221 (+18)  100 (~)   0.246 (~)       52/64      TestEDS 46, ODVariable 38, Network 34
6db3564  1257 (+1)   2222 (+1)   91 (-9)   0.215 (-0.030)  15/17      TestEDS 46, ODVariable 38, Network 34
1dfb663  1259 (+2)   2227 (+5)   83 (~)    0.228 (~)       46/49      TestEDS 46, ODVariable 38, Network 34
b3c3bc6  1262 (+3)   2232 (+5)   96 (+13)  0.224 (~)       15/17      TestEDS 49, ODVariable 38, Network 34
389b20e  1262 (=)    2232 (=)    96 (=)    0.224 (=)       0/0        TestEDS 49, ODVariable 38, Network 34

noise check on 389b20e: rebuilt unchanged gives the same graph and numbers: true.
Adding one empty function to each of 8 .py files gives communities 88 to 99 (now 96) and cohesion 0.216 to 0.237 (now 0.224).
```

`(~)` is a move small enough to be noise. `(=)` means the graph did not change. `churn` counts nodes and edges added or removed.

**Why the noise check matters.** Graphify is deterministic: the same commit gives the same graph. But one empty function, which adds one node and one edge, moved the community count of this repo anywhere from 88 to 99. Here, 3 of the 5 community moves and 4 of the 5 cohesion moves are no bigger than that. A plain trend chart would show them as changes in the architecture.

The same check on three other repos:

| repo | communities now | with one empty function added |
|---|---|---|
| Graphify-Labs/graphify, 0.9.140 | 1,529 | 1,491 to 1,529 |
| spf13/cobra (Go) | 53 | 40 to 54 |
| encode/httpx (Python) | 184 | 152 to 184 |

On Graphify's own last six commits the community count goes from 1,491 to 1,529. That looks like growth, but it is no bigger than what one empty function does.

Nodes, edges and god-node degrees do follow the code, so those are the lines worth charting.

## Found along the way

Graphify names Go symbols after the folder they sit in, and for files in the repo root that is the name of the clone. Clone [spf13/cobra](https://github.com/spf13/cobra) into `aaa` and into `bbb`, run `graphify update .` in both, and 180 of 948 node IDs differ (0.9.140). A committed graph would change between two people, or between a clone and a git worktree. `graphtrend` builds every commit in a folder with the same name to avoid it.

## How it works

1. Takes the last N first-parent commits.
2. Reads `graphify-out/graph.json` from the commit if it is there, and otherwise runs `graphify update .` on that commit in the temporary clone.
3. Computes communities, cohesion and god nodes with Graphify's own definitions.
4. Rebuilds the newest commit once per probe, each time with one empty function added to a different file. The widest move becomes the noise band.

On three commits, the counts, mean cohesion and top 10 god nodes match Graphify's own Python functions run on the same `graph.json`.

## Limits

- Tested on three Python repos and one Go repo. The Graphify run used 6 probes, the others 8.
- The band comes from 8 probes on the newest commit, so it is a minimum. More probes (`-noise 20`) can widen it.
- Each commit is a full build, about 9 seconds here, so a big repo will be slow.
- The single cohesion number is a plain mean over communities of three or more nodes. Graphify itself reports cohesion per community.
