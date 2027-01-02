import starlight from "@astrojs/starlight";
import { defineConfig } from "astro/config";

const description =
  "Fleet manages agent skills across OpenCode, Codex, Claude Code, Cursor and other AI coding harnesses from one state file, with toggles and sync.";

const jsonLd = JSON.stringify({
  "@context": "https://schema.org",
  "@type": "SoftwareApplication",
  name: "Fleet",
  url: "https://fleet.zzacong.com/",
  description,
  applicationCategory: "DeveloperApplication",
  operatingSystem: "macOS, Linux, Windows",
  isAccessibleForFree: true,
  offers: { "@type": "Offer", price: "0", priceCurrency: "USD" },
  sameAs: ["https://github.com/zzacong/fleet"],
});

// https://astro.build/config
// https://starlight.astro.build/reference/configuration/
export default defineConfig({
  site: "https://fleet.zzacong.com",
  integrations: [
    starlight({
      title: "Fleet",
      description,
      logo: {
        light: "./src/assets/fleet-logo-light.svg",
        dark: "./src/assets/fleet-logo-dark.svg",
        alt: "Fleet",
      },
      social: [
        {
          icon: "github",
          label: "GitHub",
          href: "https://github.com/zzacong/fleet",
        },
      ],
      sidebar: [
        {
          label: "Start here",
          items: [{ label: "Installation", slug: "installation" }],
        },
        {
          label: "Reference",
          items: [
            { label: "Command reference", slug: "cli" },
            { label: "Per-harness reference", slug: "harnesses" },
            { label: "State file schema", slug: "state-file" },
            { label: "Undo & escape hatches", slug: "undo" },
          ],
        },
      ],
      customCss: ["./src/styles/home.css"],
      head: [
        {
          tag: "meta",
          attrs: {
            property: "og:image",
            content: "https://fleet.zzacong.com/og-image.png",
          },
        },
        {
          tag: "meta",
          attrs: { property: "og:image:width", content: "1200" },
        },
        {
          tag: "meta",
          attrs: { property: "og:image:height", content: "630" },
        },
        {
          tag: "meta",
          attrs: {
            property: "og:image:alt",
            content: "Fleet — manage agent skills across AI coding agents",
          },
        },
        {
          tag: "meta",
          attrs: { property: "og:type", content: "website" },
        },
        {
          tag: "meta",
          attrs: { property: "og:locale", content: "en_US" },
        },
        {
          tag: "script",
          attrs: { type: "application/ld+json" },
          content: jsonLd,
        },
      ],
    }),
  ],
});
