# seetok logo suggestions

<!-- TOC -->

- [seetok logo suggestions](#seetok-logo-suggestions)
  - [Context and constraints](#context-and-constraints)
  - [Palette](#palette)
  - [1. Token eye](#1-token-eye)
  - [2. Lens over token bars](#2-lens-over-token-bars)
  - [3. Watched token stack](#3-watched-token-stack)
  - [4. Pixel eye (modular architecture)](#4-pixel-eye-modular-architecture)
  - [5. Meter eye](#5-meter-eye)
  - [Decision](#decision)
  - [Comparison](#comparison)
  - [Drafts](#drafts)
  - [Next steps](#next-steps)

<!-- TOC -->

## Context and constraints

seetok means **"see tokens"** (pt-BR: "ver os tokens"). It reads the usage data that AI coding tools already keep on the computer and shows how many tokens were used and what they cost. It never changes those files. A good logo says "look at your token usage", clearly and calmly.

Constraints for every proposal:

- Original artwork drawn from scratch (clean-room rule, plan section 4): no shapes, icons or colors from the reference projects, and no logo or color of Anthropic, OpenCode, Cursor or any other AI tool.
- Works as a 16x16 favicon, so the mark is made of 2 to 4 flat shapes.
- Works on the **light and dark** themes. Each `*-icon.svg` switches colors by itself with `prefers-color-scheme`, so one file serves as the favicon in both themes. The `*-light.svg` and `*-dark.svg` lockups (mark + wordmark) use fixed colors for docs and the README.
- Hand-written SVG, no embedded fonts. The wordmark uses the system font stack: "see" in the text color, "tok" in the accent color, so the name reads as "see tok(ens)".

## Palette

| Role | Light theme | Dark theme |
|------|-------------|------------|
| Text and outlines | `#1A1C22` | `#E6E8EF` |
| Accent (violet) | `#5B3FD9` | `#A792FF` |
| Second accent (teal) | `#0E8A7E` | `#4FD1C5` |
| Background | `#FFFFFF` | `#14161C` |
| Muted | `#C9CCD6` | `#3A3E4A` |

The accent has two tones so it keeps enough contrast on both backgrounds. The final values can become the Material 3 seed color of the UI (plan 7.12).

## 1. Token eye

An eye whose iris is a coin with a hexagon in the center (a "token").

- Meaning: the most direct reading of the name, "see" + "token".
- Strengths: a very simple shape. It reads well at 16 px and fits a favicon or app icon.
- Risk: eye icons are common, but the hexagon iris gives it its own look.

## 2. Lens over token bars

A magnifying glass over three bars of a chart.

- Meaning: inspect your usage. The bars show the dashboard.
- Strengths: everyone knows the magnifier means "look closer", and the bars say "metrics". It is clear at every size.
- Risk: magnifier-plus-chart is a common pattern for analytics products, so it looks less distinctive.

## 3. Watched token stack

A stack of three coins. The top coin has an eye on it.

- Meaning: your tokens, under watch. The coins also suggest cost.
- Strengths: the most illustrative option, and friendly in the README and docs.
- Risk: it has the most detail, so at 16 px it becomes a colored blob. A favicon would need a simpler version.

## 4. Pixel eye (modular architecture)

An eye built from square bricks with a plus-shaped iris.

- Meaning: tokens are small units, and seetok is built from bricks (the modular architecture of plan 5.5, where each AI tool plugs in as its own brick).
- Strengths: a unique, playful look that matches the modular design.
- Risk: the gaps between bricks blur at 16 px. A favicon would need a version with fewer bricks.

## 5. Meter eye

A gauge with a needle. Its lower curve closes the shape into an eye.

- Meaning: seetok works like a meter reader. It reads the meters the tools already have and never touches them, which is the beginner analogy in the docs (plan 8.9).
- Strengths: it says "measurement", and it stays readable at small sizes.
- Risk: it can look like a speed or performance tool more than a usage or cost tool.

## Decision

**Chosen (maintainer, 2026-12-05): 4. Pixel eye (modular architecture).** It matches the modular architecture of seetok (plan 5.5). Drafts 1, 2, 3 and 5 stay in `plans/logos/` only as history; they are not used anywhere else. Phase 8 of the plan implements the chosen logo, including a simplified favicon with fewer, larger bricks, because the full mark blurs at 16 px.

## Comparison

| # | Concept | Says "see tokens" | 16 px favicon | Distinctive | Ties to the design |
|---|---------|-------------------|---------------|-------------|--------------------|
| 1 | Token eye | Strong | Good | Medium | Name |
| 2 | Lens over token bars | Medium | Good | Low | Dashboard |
| 3 | Watched token stack | Strong | Weak | Medium | Cost |
| 4 | Pixel eye (modular architecture) | Medium | Weak | High | Modular architecture |
| 5 | Meter eye | Medium | Good | Medium | "Meter reader" analogy |

**Original recommendation (superseded by the decision above):** **1. Token eye**. It is the most direct translation of "see tokens", it stays clear at 16 px and it works on both themes without changes. The runner-up is 4 (Pixel eye) if a more distinctive look that matches the modular design matters more than legibility at small sizes.

## Drafts

Open `plans/logos/preview.html` in a browser. It shows every draft at 128, 48, 32 and 16 px on the light and dark themes.

| # | Adaptive icon (favicon) | Lockup, light | Lockup, dark |
|---|-------------------------|---------------|--------------|
| 1 | [icon](logos/logo-1-token-eye-icon.svg) | [light](logos/logo-1-token-eye-light.svg) | [dark](logos/logo-1-token-eye-dark.svg) |
| 2 | [icon](logos/logo-2-lens-bars-icon.svg) | [light](logos/logo-2-lens-bars-light.svg) | [dark](logos/logo-2-lens-bars-dark.svg) |
| 3 | [icon](logos/logo-3-coin-stack-icon.svg) | [light](logos/logo-3-coin-stack-light.svg) | [dark](logos/logo-3-coin-stack-dark.svg) |
| 4 | [icon](logos/logo-4-pixel-eye-icon.svg) | [light](logos/logo-4-pixel-eye-light.svg) | [dark](logos/logo-4-pixel-eye-dark.svg) |
| 5 | [icon](logos/logo-5-meter-eye-icon.svg) | [light](logos/logo-5-meter-eye-light.svg) | [dark](logos/logo-5-meter-eye-dark.svg) |

## Next steps

1. Done: the maintainer picked draft 4 (Pixel eye).
2. Phase 8 of the plan turns draft 4 into `web/icon.svg` (favicon and UI), `docs/logo/` (lockups and PNG exports) and `docs/brand.md` (palette, clear space, minimum size, what not to do). The other drafts stay in `plans/logos/` for the record.
