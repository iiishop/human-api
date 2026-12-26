import { immediate } from "./motion";
import { useEffect, useState } from "react";
import { motion } from "motion/react";
export function notify(text: string) {
  window.dispatchEvent(new CustomEvent("human-notice", { detail: text }));
}
export function Notices() {
  const [items, set] = useState<string[]>([]);
  useEffect(() => {
    function add(e: Event) {
      const text = (e as CustomEvent<string>).detail;
      set((prev) => [text, ...prev.filter((t) => t !== text)].slice(0, 3));
    }
    window.addEventListener("human-notice", add);
    return () => window.removeEventListener("human-notice", add);
  }, []);
  return (
    <div className="notices" aria-live="polite">
      {items.map((text) => (
        <Notice
          key={text}
          text={text}
          remove={() => set((old) => old.filter((t) => t !== text))}
        />
      ))}
    </div>
  );
}
function Notice({ text, remove }: { text: string; remove: () => void }) {
  const [paused, pause] = useState(false);
  const reduced = immediate();
  useEffect(() => {
    if (!paused) {
      const timer = setTimeout(remove, 3200);
      return () => clearTimeout(timer);
    }
  }, [paused, text]);
  return (
    <motion.div
      initial={reduced ? false : { opacity: 0, y: -6 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: 0.18 }}
      className="row"
      onHoverStart={() => pause(true)}
      onHoverEnd={() => pause(false)}
      onFocus={() => pause(true)}
      onBlur={() => pause(false)}
    >
      {text}
      <button aria-label="关闭提示" onClick={remove}>
        ×
      </button>
    </motion.div>
  );
}
