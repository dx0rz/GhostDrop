import { useEffect, useState } from "react";

const card =
  "rounded-3xl border border-cyan-300/25 bg-black/70 p-5 shadow-[0_0_28px_rgba(0,180,220,0.16)] backdrop-blur-md";

export default function App() {
  const [devices, setDevices] = useState([]);
  const [clipboard, setClipboard] = useState(["Clipboard sync connected"]);

  useEffect(() => {
    const t = setInterval(() => {
      setDevices((prev) =>
        prev.length ? prev : ["Scanning GhostDrop nodes..."],
      );
    }, 1200);
    return () => clearInterval(t);
  }, []);

  return (
    <div className="min-h-screen bg-[radial-gradient(circle_at_12%_8%,#0f181d_0%,transparent_42%),radial-gradient(circle_at_88%_86%,#161a20_0%,transparent_48%),linear-gradient(130deg,#020202,#0a0a0a)] text-cyan-50 p-4 md:p-6 font-['Sora']">
      <div className="grid gap-4 md:grid-cols-2">
        <section className={card}>
          <h1 className="text-3xl font-semibold text-cyan-300">
            GhostDrop Dashboard
          </h1>
          <div className="mt-4 rounded-2xl border-2 border-dashed border-cyan-300/60 h-56 grid place-items-center text-cyan-100/80">
            Central Drop Zone
          </div>
          <div className="mt-4">
            <p className="mb-2 text-cyan-200">Transfer Graph (MB/s)</p>
            <div className="h-28 rounded-xl bg-cyan-400/10 border border-cyan-300/30" />
          </div>
        </section>
        <section className={card}>
          <p className="text-xl text-fuchsia-300">Discovered Devices</p>
          <div className="mt-3 space-y-2 max-h-52 overflow-auto">
            {devices.map((d, i) => (
              <div
                key={i}
                className="border-b border-cyan-200/20 pb-2 text-cyan-100/80"
              >
                {d}
              </div>
            ))}
          </div>
          <p className="mt-4 text-xl text-fuchsia-300">Clipboard History</p>
          <div className="mt-3 space-y-2 max-h-44 overflow-auto">
            {clipboard.map((c, i) => (
              <div
                key={i}
                className="border-b border-cyan-200/20 pb-2 text-cyan-100/80"
              >
                {c}
              </div>
            ))}
          </div>
        </section>
      </div>
    </div>
  );
}
