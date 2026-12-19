export function canonicalHost(request: Request) {
  const host = request.headers.get("host")?.split(":")[0].toLowerCase();
  if (host === "www.deployatmidnight.com") {
    const url = new URL(request.url);
    url.protocol = "https:";
    url.hostname = "deployatmidnight.com";
    url.port = "";
    return Response.redirect(url, 308);
  }
}
