(() => {
  try {
    const saved = localStorage.getItem("routeweaver-theme") || "system";
    const resolved =
      saved === "system"
        ? window.matchMedia("(prefers-color-scheme: dark)").matches
          ? "dark"
          : "light"
        : saved;
    if (resolved === "light" || resolved === "dark") {
      const root = document.documentElement;
      root.classList.remove("light", "dark");
      root.classList.add(resolved);
      root.style.colorScheme = resolved;
    }
  } catch {
    // Ignore storage/matchMedia failures in restricted environments.
  }
})();
