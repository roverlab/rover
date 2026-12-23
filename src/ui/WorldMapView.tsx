import { Canvas, Image, View } from "nsgo";
import { COUNTRY_MAP_POINTS, WORLD_MAP_ASPECT } from "./worldMap";
import lightMap from "./world-map-light.png";
import darkMap from "./world-map-dark.png";
import { isDark } from "./ui";

export function WorldMap(props: { code: string }) {
  return (
    <View class="relative w-full" style={{ height: 118 }}>
      <Image
        src={isDark() ? darkMap : lightMap}
        alt=""
        class="h-full w-full"
        style={{ objectFit: "contain" }}
      />
      <Canvas
        class="absolute inset-0 h-full w-full"
        draw={(cx, size) => {
          const w = size.width;
          const h = size.height;
          if (w <= 0 || h <= 0) return;
          cx.clearRect(0, 0, w, h);
          const mapW = Math.min(w, h * WORLD_MAP_ASPECT);
          const mapH = mapW / WORLD_MAP_ASPECT;
          const ox = (w - mapW) / 2;
          const oy = (h - mapH) / 2;
          const code = String(props.code ?? "").trim().toUpperCase();
          const point = code ? COUNTRY_MAP_POINTS[code] : null;
          if (!point) return;
          const dark = isDark();
          const mx = ox + point[0] * mapW;
          const my = oy + point[1] * mapH;
          const color = dark ? "#5c9aff" : "#3b82f6";
          cx.strokeStyle = dark ? "rgba(92,154,255,0.45)" : "rgba(59,130,246,0.45)";
          cx.lineWidth = 1.4;
          cx.beginPath();
          cx.arc(mx, my, 9, 0, Math.PI * 2);
          cx.stroke();
          cx.fillStyle = color;
          cx.beginPath();
          cx.arc(mx, my, 4.4, 0, Math.PI * 2);
          cx.fill();
          cx.strokeStyle = dark ? "#0b0f19" : "#ffffff";
          cx.lineWidth = 1.5;
          cx.stroke();
        }}
      />
    </View>
  );
}
