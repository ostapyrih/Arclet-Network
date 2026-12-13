export async function prepareJar(file, screen) {
  const [width, height] = screen ? screen.toLowerCase().split('x').map(Number) : [0, 0];
  if (screen && ![width, height].every(n => Number.isInteger(n) && n >= 1 && n <= 1024))
    throw Error('Use a screen size from 1x1 to 1024x1024.');
  const root = '/id/java/';
  const [module, archive] = await Promise.all([import('./j2me.js'), fetch(root + 'j2me-classes.zip')]);
  if (!archive.ok) throw Error('Could not load the Java ME class library.');
  const vm = await module.default({locateFile: name => root + name});
  const library = new Uint8Array(await archive.arrayBuffer()), jar = new Uint8Array(await file.arrayBuffer());
  const libPtr = vm._malloc(library.length), jarPtr = vm._malloc(jar.length);
  let prepared;
  try {
    if (!libPtr || !jarPtr) throw Error('Not enough browser memory to prepare this game.');
    vm.HEAPU8.set(library, libPtr);
    vm.HEAPU8.set(jar, jarPtr);

    const size = vm._convert_web(libPtr, library.length, jarPtr, jar.length, width, height);
    if (!size) throw Error(vm.UTF8ToString(vm._conversion_error()) || 'Could not convert this JAR.');
    const start = vm._converted_web();
    prepared = vm.HEAPU8.slice(start, start + size);
  } finally {
    vm._free(jarPtr);
    vm._free(libPtr);
  }
  const cacheSize = 112, blockSize = 8192;
  const header = new Uint8Array(16 + cacheSize), fields = new DataView(header.buffer);
  header.set([74, 50, 80, 75]); // J2PK
  fields.setUint32(4, 1, true);
  fields.setUint32(12, new DataView(prepared.buffer).getUint32(cacheSize + 4, true), true);
  header.set(prepared.subarray(0, cacheSize), 16);
  const parts = [header];
  let length = header.length;
  for (let pos = cacheSize; pos < prepared.length; pos += blockSize) {
    let block = prepared.subarray(pos, pos + blockSize);
    if (typeof CompressionStream !== 'undefined') {
      const stream = new Blob([block]).stream().pipeThrough(new CompressionStream('deflate'));
      const zlib = new Uint8Array(await new Response(stream).arrayBuffer());
      const compressed = zlib.subarray(2, -4); // strip the zlib wrapper around DEFLATE
      if (compressed.length < block.length) block = compressed;
    }
    const prefix = new DataView(new ArrayBuffer(4));
    prefix.setUint32(0, block.length, true);
    parts.push(prefix, block);
    length += 4 + block.length;
  }
  fields.setUint32(8, length, true);
  return new Blob(parts);
}
