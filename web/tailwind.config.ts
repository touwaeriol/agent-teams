import typography from "@tailwindcss/typography";
import animate from "tailwindcss-animate";
import type { Config } from "tailwindcss";
import plugin from "tailwindcss/plugin";

const token = (name: string) => `hsl(var(--${name}) / <alpha-value>)`;

export default {
  darkMode: ["class"],
  // hover: / group-hover: only where a real pointer can hover. iOS treats a tap that changes visibility through
  // :hover as a hover and needs a second tap to click (#120); Tailwind v4 does this by default.
  future: { hoverOnlyWhenSupported: true },
  content: ["./index.html", "./src/**/*.{ts,tsx,vue}"],
  theme: {
    container: { center: true, padding: "1.25rem", screens: { "2xl": "1360px" } },
    extend: {
      // md = the medium pane of lib/layout.ts (two columns from 700px); lg (1024) = expanded, the desktop layout.
      screens: { md: "700px" },
      fontFamily: {
        sans: ["var(--font-sans)"], // per platform, styles/base.css
        mono: ["JetBrains Mono", "ui-monospace", "monospace"],
      },
      colors: {
        border: token("border"),
        input: token("input"),
        ring: token("ring"),
        background: token("background"),
        foreground: token("foreground"),
        panel: token("panel"),
        raised: token("raised"),
        well: token("well"),
        sidebar: token("sidebar"),
        brand: token("brand"),
        primary: { DEFAULT: token("primary"), foreground: token("primary-foreground") },
        secondary: { DEFAULT: token("secondary"), foreground: token("secondary-foreground") },
        destructive: { DEFAULT: token("destructive"), foreground: token("destructive-foreground") },
        muted: { DEFAULT: token("muted"), foreground: token("muted-foreground") },
        accent: { DEFAULT: token("accent"), foreground: token("accent-foreground") },
        popover: { DEFAULT: token("popover"), foreground: token("popover-foreground") },
        card: { DEFAULT: token("card"), foreground: token("card-foreground") },
        ok: token("ok"),
        info: token("info"),
        warn: token("warn"),
        bad: token("bad"),
        review: token("review"),
      },
      borderRadius: { lg: "var(--radius)", md: "calc(var(--radius) - 2px)", sm: "calc(var(--radius) - 4px)" },
    },
  },
  plugins: [
    animate,
    typography,
    // Reduced motion follows <html data-motion> (lib/motion.ts: the system setting or the user's choice in 外观);
    // use these instead of motion-safe: / motion-reduce:, which only see the system setting.
    plugin(({ addVariant }) => {
      addVariant("motion-on", 'html[data-motion="full"] &');
      addVariant("motion-off", 'html[data-motion="reduce"] &');
      // Inside the shell's one-column layout (phones: ShellFrame sets data-single), where NavBar and the back button show.
      addVariant("single", "[data-single] &");
      // Devices without a hovering fine pointer (phones, tablets): the complement of hoverOnlyWhenSupported's query,
      // for controls that hover reveals on desktop and that must stay shown there.
      addVariant("touch", "@media not all and (hover: hover) and (pointer: fine)");
      // The page column (ShellFrame's [data-main], a `page` container) at least 640 wide, whatever the window: beside a
      // rail and a list column a 1000px window leaves the page ~500. iOS 15 has no container queries: the window width.
      addVariant("page-sm", ["@container page (min-width: 640px)", "@supports not (container-type: inline-size) { @media (min-width: 640px) { & } }"]);
    }),
  ],
} satisfies Config;
