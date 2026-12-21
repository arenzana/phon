import type { Plugin } from 'vite';

// The artboards are specified in px, and the app is written in px to match
// them one to one. This turns every px length into rem at build time, so the
// interface-size setting (root font size) scales type, icons, spacing and hit
// targets together. Hairlines (1px and below) and media queries stay in px.
export function pxToRem(): Plugin {
  const convert = (code: string) =>
    code.replace(/(?<![\w.#-])(\d*\.?\d+)px\b/g, (m, n: string) => {
      const v = parseFloat(n);
      return v <= 1 ? m : `${+(v / 16).toFixed(4)}rem`;
    });
  return {
    name: 'phon-px-to-rem',
    enforce: 'pre',
    transform(code, id) {
      const file = id.split('?')[0];
      if (!/\/src\/.*\.(tsx|css)$/.test(file)) return null;
      if (file.endsWith('.css')) {
        // keep @media conditions in px
        return { code: code.split(/(@media[^{]+\{)/).map((part, i) => (i % 2 ? part : convert(part))).join(''), map: null };
      }
      return { code: convert(code), map: null };
    },
  };
}
