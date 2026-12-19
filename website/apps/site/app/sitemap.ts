import type { MetadataRoute } from "next";
import { docsNavigation } from "../../docs/app/docs/navigation";

export default function sitemap(): MetadataRoute.Sitemap {
  const lastModified = new Date("2026-08-27T00:00:00Z");
  const docsRoutes = docsNavigation.flatMap((group) =>
    group.items.map((item) => item.href),
  );

  return [
    {
      url: "https://deployatmidnight.com/",
      lastModified,
      changeFrequency: "weekly",
      priority: 1,
    },
    ...docsRoutes.map((path) => ({
      url: `https://deployatmidnight.com${path}`,
      lastModified,
      changeFrequency: "weekly" as const,
      priority: path === "/docs" ? 0.9 : 0.7,
    })),
  ];
}
