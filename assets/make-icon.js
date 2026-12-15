// Regenerates assets/icon.ico from the app's SVG icon.
//
//   node assets/make-icon.js
//
// Needs Playwright (any recent version) to rasterise the SVG. The result is
// committed, so this only has to run when the icon design changes.
const fs = require('fs');
const path = require('path');
const { chromium } = require('playwright');

const SVG = path.join(__dirname, '..', 'internal', 'server', 'web', 'icon.svg');
const OUT = path.join(__dirname, 'icon.ico');
const SIZES = [16, 20, 24, 32, 40, 48, 64, 256];

// Small sizes are stored as classic bitmaps, which every tool that reads
// icons understands; only the 256-pixel image is a PNG, as is customary.
function bitmapEntry(size, rgba) {
  const maskRow = ((size + 31) >> 5) << 2;
  const buf = Buffer.alloc(40 + size * size * 4 + maskRow * size);
  buf.writeUInt32LE(40, 0);
  buf.writeInt32LE(size, 4);
  buf.writeInt32LE(size * 2, 8); // colour rows plus mask rows
  buf.writeUInt16LE(1, 12);
  buf.writeUInt16LE(32, 14);
  buf.writeUInt32LE(size * size * 4 + maskRow * size, 20);
  for (let y = 0; y < size; y++) {
    const src = (size - 1 - y) * size * 4; // bitmaps are stored bottom-up
    for (let x = 0; x < size; x++) {
      const s = src + x * 4;
      const d = 40 + (y * size + x) * 4;
      buf[d] = rgba[s + 2];
      buf[d + 1] = rgba[s + 1];
      buf[d + 2] = rgba[s];
      buf[d + 3] = rgba[s + 3];
      if (rgba[s + 3] === 0) buf[40 + size * size * 4 + y * maskRow + (x >> 3)] |= 0x80 >> (x & 7);
    }
  }
  return buf;
}

(async () => {
  const svg = fs.readFileSync(SVG, 'utf8');
  const browser = await chromium.launch();
  const page = await browser.newPage();
  const images = await page.evaluate(async ({ svg, sizes }) => {
    const out = [];
    for (const size of sizes) {
      const sized = svg.replace('<svg ', `<svg width="${size}" height="${size}" `);
      const img = new Image();
      img.src = `data:image/svg+xml;base64,${btoa(sized)}`;
      await img.decode();
      const canvas = document.createElement('canvas');
      canvas.width = size;
      canvas.height = size;
      const ctx = canvas.getContext('2d');
      ctx.drawImage(img, 0, 0, size, size);
      out.push(size === 256
        ? { size, png: canvas.toDataURL('image/png').split(',')[1] }
        : { size, rgba: Array.from(ctx.getImageData(0, 0, size, size).data) });
    }
    return out;
  }, { svg, sizes: SIZES });
  await browser.close();

  const entries = images.map((i) => ({
    size: i.size,
    data: i.png ? Buffer.from(i.png, 'base64') : bitmapEntry(i.size, i.rgba),
  }));
  const header = Buffer.alloc(6 + 16 * entries.length);
  header.writeUInt16LE(1, 2); // type: icon
  header.writeUInt16LE(entries.length, 4);
  let offset = header.length;
  entries.forEach((e, n) => {
    const at = 6 + 16 * n;
    header[at] = e.size & 0xff; // 256 is written as 0
    header[at + 1] = e.size & 0xff;
    header.writeUInt16LE(1, at + 4);
    header.writeUInt16LE(32, at + 6);
    header.writeUInt32LE(e.data.length, at + 8);
    header.writeUInt32LE(offset, at + 12);
    offset += e.data.length;
  });
  fs.writeFileSync(OUT, Buffer.concat([header, ...entries.map((e) => e.data)]));
  console.log(`${OUT}: ${SIZES.join(', ')} px, ${offset} bytes`);
})();
