import type { Metadata, Viewport } from "next";
import "./globals.css";

const siteUrl = "https://deployatmidnight.com";

export const metadata: Metadata = {
  metadataBase: new URL(siteUrl),
  title: "Midnight — Open-source PaaS for your own server",
  description:
    "Create, configure, deploy, and operate apps on infrastructure you control with topology, staged changes, deployment evidence, CLI, API, and in-app guides.",
  alternates: {
    canonical: "/",
  },
  openGraph: {
    type: "website",
    url: "/",
    siteName: "Midnight",
    title: "Midnight — Deploy to your own server",
    description:
      "Topology, staged changes, builds, releases, routes, logs, health, and rollback on a Linux VM you control.",
    images: [
      {
        url: "/og.png",
        width: 1731,
        height: 909,
        alt: "Midnight — Deploy to your own server",
      },
    ],
  },
  twitter: {
    card: "summary_large_image",
    title: "Midnight — Deploy to your own server",
    description:
      "An open-source PaaS with a topology-first control plane, built for one Linux VM first.",
    images: ["/og.png"],
  },
  robots: {
    index: true,
    follow: true,
  },
};

export const viewport: Viewport = {
  width: "device-width",
  initialScale: 1,
  themeColor: "#0a0a0b",
  colorScheme: "dark",
};

export default function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>) {
  return (
    <html lang="en">
      <body>{children}</body>
    </html>
  );
}
