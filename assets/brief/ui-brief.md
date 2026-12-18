UI brief (SHIP): rules for screens and components
- Spacing: use one scale (4, 8, 12, 16, 24, 32). No one-off pixel values.
- Type: one type scale (a few sizes and weights). Reuse it; do not invent sizes per screen.
- Every data view has three extra states: empty (say what to do next), loading, and error (say what failed and offer retry).
- Touch targets are at least 44px (iOS/web) or 48dp (Android/Flutter), with space between them.
- Contrast: text at least 4.5:1 against its background, large text and icons at least 3:1. Never rely on color alone.
- No lorem ipsum, "TODO", "Placeholder" or sample names in shipped text. Write real copy.
- Every control and image has an accessible label (label, alt, semanticsLabel). Icon-only buttons too.
- Keyboard and focus: all actions reachable without a pointer, with a visible focus state.
- Reuse existing components and theme tokens before adding new ones.
