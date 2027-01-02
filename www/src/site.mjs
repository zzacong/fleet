export const description =
  "Fleet manages agent skills across OpenCode, Codex, Claude Code, Cursor and other AI coding harnesses from one state file, with toggles and sync.";

export const jsonLd = JSON.stringify({
  "@context": "https://schema.org",
  "@type": "SoftwareApplication",
  name: "Fleet",
  url: "https://fleet.zzacong.com/",
  description,
  applicationCategory: "DeveloperApplication",
  operatingSystem: "macOS, Linux",
  isAccessibleForFree: true,
  offers: { "@type": "Offer", price: "0", priceCurrency: "USD" },
  sameAs: ["https://github.com/zzacong/fleet"],
});
