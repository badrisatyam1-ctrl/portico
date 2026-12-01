# Contributing to Portico

Portico is at the design stage, which is the cheapest time to change it. You do not need to write Go to help.

## Ways to help right now

| You have | Do this | Where |
|---|---|---|
| 5 minutes | Tell us how your company handles AI keys, MCP servers and skills today | [Use case issue](https://github.com/caoergou/portico/issues/new?template=use-case.yml) |
| 15 minutes | Point out a flaw in the design: a missing concept, a hook in the wrong mode, a security gap | [Design feedback issue](https://github.com/caoergou/portico/issues/new?template=design-feedback.yml) |
| 30 minutes | Write a plugin manifest for a vendor or MCP server you use | Pull request to [`plugins/`](plugins/) |
| An idea | Start a conversation before it becomes a proposal | [Discussions](https://github.com/caoergou/portico/discussions) |

Issues labeled [`good first issue`](https://github.com/caoergou/portico/labels/good%20first%20issue) are small and self-contained.

## Writing a plugin manifest

Plugin manifests are the best first contribution. Each one tests whether the [manifest format](docs/plugin-manifest.md) can describe a real API.

1. Copy one of the files in [`plugins/`](plugins/) to `plugins/<kind>/<vendor>.yaml`.
2. Fill it in from the vendor's **public** documentation. Put links to the endpoint and pricing pages in the comment at the top, along with the date you read them.
3. If the format cannot express something about this vendor, that is the most useful thing you can report. Write it in the pull request description.
4. Never include real keys, tokens or internal URLs.

## Proposing a design change

Small changes can go straight to a pull request against `docs/`. For anything that changes a concept, a hook or the manifest format:

1. Open a design feedback issue describing the problem first. Leave the solution for later.
2. Once there is rough agreement, send a pull request that updates the affected docs.
3. Note in the pull request what you considered and rejected.

## Code

There is no code yet. When the data plane skeleton lands, this file will cover building, testing and the Go style we follow.

## Language

English is the working language for issues and pull requests so everyone can follow. Chinese is welcome too; someone will help translate.

## Conduct

Be kind and assume good faith. See [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).
