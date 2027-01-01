// Keep the version and a digest prefix visible even for long registry paths.
export function imageLabel(image?: string, tag?: string) {
  const [ref = "", digest] = (image || "").split("@");
  if (image && !digest && image.length <= 48) return image;
  const short = (value: string) =>
    value.replace(/^(?:sha256:)?([a-f0-9]{12})[a-f0-9]{52}$/i, "$1…");
  const name = ref.split("/").pop() || "";
  const version = name.includes(":") ? name.slice(name.lastIndexOf(":") + 1) : "";
  return [short(version || tag || name), digest && short(digest)]
    .filter((part, i, all) => part && all.indexOf(part) === i)
    .join(" · ");
}
