import { useSyncExternalStore } from "react";

export function immediate() {
  return (
    document.documentElement.hasAttribute("data-keyboard") ||
    matchMedia("(prefers-reduced-motion: reduce)").matches
  );
}
function subscribe(change: () => void) {
  const query = matchMedia("(prefers-reduced-motion: reduce)");
  function update() {
    if (immediate()) {
      for (const animation of document.getAnimations()) {
        if (
          animation.playState === "running" &&
          animation.playbackRate !== 0 &&
          animation.effect?.getTiming().iterations !== Infinity
        )
          animation.finish();
      }
    }
    change();
  }
  function input(event: Event) {
    const keyboard = event.type === "keydown";
    if (document.documentElement.hasAttribute("data-keyboard") === keyboard)
      return;
    document.documentElement.toggleAttribute("data-keyboard", keyboard);
    update();
  }
  query.addEventListener("change", update);
  window.addEventListener("keydown", input, true);
  window.addEventListener("pointerdown", input, true);
  return () => {
    query.removeEventListener("change", update);
    window.removeEventListener("keydown", input, true);
    window.removeEventListener("pointerdown", input, true);
  };
}
export function useInstantMotion() {
  return useSyncExternalStore(subscribe, immediate);
}
