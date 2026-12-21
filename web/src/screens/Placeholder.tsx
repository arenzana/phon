// SPDX-License-Identifier: AGPL-3.0-or-later
// Stand-in for a screen that is not built yet.
export function Placeholder(p: { title: string }) {
  return (
    <div class="screen">
      <div style="padding: 8px 4px 0"><h1 class="serif" style="font-size: 26px; letter-spacing: -0.3px; line-height: 1.1">{p.title}</h1></div>
    </div>
  );
}
