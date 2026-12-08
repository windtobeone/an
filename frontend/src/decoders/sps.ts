/**
 * Split an Annex-B H.264 byte buffer into individual NAL unit payloads (without start codes).
 */
export function splitAnnexBNALs(data: Uint8Array): Uint8Array[] {
  const nals: Uint8Array[] = []
  let i = 0
  let nalStart = -1

  while (i < data.length) {
    const isStart4 =
      i + 3 < data.length &&
      data[i] === 0x00 &&
      data[i + 1] === 0x00 &&
      data[i + 2] === 0x00 &&
      data[i + 3] === 0x01
    const isStart3 =
      !isStart4 &&
      i + 2 < data.length &&
      data[i] === 0x00 &&
      data[i + 1] === 0x00 &&
      data[i + 2] === 0x01

    if (isStart4 || isStart3) {
      if (nalStart !== -1 && i > nalStart) {
        nals.push(data.subarray(nalStart, i))
      }
      i += isStart4 ? 4 : 3
      nalStart = i
      continue
    }
    i++
  }

  if (nalStart !== -1 && nalStart < data.length) {
    nals.push(data.subarray(nalStart))
  }
  return nals
}

/**
 * Extract WebCodecs codec string (e.g. "avc1.42e01f") from an Annex-B H.264 config buffer containing an SPS NAL (type 7).
 */
export function extractH264CodecString(configPayload: Uint8Array): string {
  const nals = splitAnnexBNALs(configPayload)
  for (const nal of nals) {
    if (nal.length >= 4 && (nal[0] & 0x1f) === 7) {
      const profileIdc = nal[1].toString(16).padStart(2, '0')
      const constraintFlags = nal[2].toString(16).padStart(2, '0')
      const levelIdc = nal[3].toString(16).padStart(2, '0')
      return `avc1.${profileIdc}${constraintFlags}${levelIdc}`
    }
  }
  return 'avc1.42e01f'
}

