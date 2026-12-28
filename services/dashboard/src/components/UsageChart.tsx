import { Bar, BarChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import type { Point } from "../lib/usage";

const compact = new Intl.NumberFormat("en-US", { notation: "compact" });

export default function UsageChart({ points }: { points: Point[] }) {
  return (
    <ResponsiveContainer width="100%" height={240}>
      <BarChart data={points} margin={{ top: 8, right: 8, left: 0, bottom: 0 }}>
        <CartesianGrid strokeDasharray="3 3" vertical={false} />
        <XAxis dataKey="label" minTickGap={24} tick={{ fontSize: 11 }} />
        <YAxis width={56} allowDecimals={false} tick={{ fontSize: 11 }} tickFormatter={(v: number) => compact.format(v)} />
        <Tooltip formatter={(value) => [Number(value).toLocaleString("en-US"), "Quantity"]} />
        <Bar dataKey="quantity" fill="#4f7cff" isAnimationActive={false} />
      </BarChart>
    </ResponsiveContainer>
  );
}