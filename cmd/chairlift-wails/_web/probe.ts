export function readProbe(search: number) {
  const params = new URLSearchParams(search);
  return {
    heading: params.get("mode") === "first-run" ? "First-run setup" : "Command center",
    goVersion: params.get("go"),
  };
}
