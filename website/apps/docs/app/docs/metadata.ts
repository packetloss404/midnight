import type { Metadata } from "next";

export function docsMetadata(
  path: string,
  title: string,
  description: string,
): Metadata {
  return {
    title: `${title} | Midnight Docs`,
    description,
    alternates: {
      canonical: path,
    },
    openGraph: {
      type: "article",
      url: path,
      siteName: "Midnight",
      title: `${title} | Midnight Docs`,
      description,
      images: [
        {
          url: "/og.png",
          width: 1731,
          height: 909,
          alt: "Midnight — deploy to your own server",
        },
      ],
    },
    twitter: {
      card: "summary_large_image",
      title: `${title} | Midnight Docs`,
      description,
      images: ["/og.png"],
    },
  };
}
