// Test-only OOXML packages. The application never parses documents in the browser.
const prefix = 'application/vnd.openxmlformats-officedocument.'
export const officeMimes = { docx: prefix + 'wordprocessingml.document', pptx: prefix + 'presentationml.presentation', xlsx: prefix + 'spreadsheetml.sheet' }

function crc32(bytes) {
  let crc = 0xffffffff
  for (const byte of bytes) {
    crc ^= byte
    for (let i = 0; i < 8; i++) crc = (crc >>> 1) ^ ((crc & 1) ? 0xedb88320 : 0)
  }
  return (crc ^ 0xffffffff) >>> 0
}

function zip(files) {
  const chunks = [], directory = []
  let offset = 0
  for (const [name, text] of Object.entries(files)) {
    const filename = Buffer.from(name), data = Buffer.from(text), crc = crc32(data)
    const local = Buffer.alloc(30)
    local.writeUInt32LE(0x04034b50); local.writeUInt16LE(20, 4)
    local.writeUInt32LE(crc, 14); local.writeUInt32LE(data.length, 18); local.writeUInt32LE(data.length, 22); local.writeUInt16LE(filename.length, 26)
    chunks.push(local, filename, data)
    const central = Buffer.alloc(46)
    central.writeUInt32LE(0x02014b50); central.writeUInt16LE(20, 4); central.writeUInt16LE(20, 6)
    central.writeUInt32LE(crc, 16); central.writeUInt32LE(data.length, 20); central.writeUInt32LE(data.length, 24); central.writeUInt16LE(filename.length, 28); central.writeUInt32LE(offset, 42)
    directory.push(central, filename)
    offset += local.length + filename.length + data.length
  }
  const end = Buffer.alloc(22), central = Buffer.concat(directory)
  end.writeUInt32LE(0x06054b50); end.writeUInt16LE(Object.keys(files).length, 8); end.writeUInt16LE(Object.keys(files).length, 10)
  end.writeUInt32LE(central.length, 12); end.writeUInt32LE(offset, 16)
  return Buffer.concat([...chunks, central, end])
}

export function officeFixture(kind, broken = false) {
  const main = { docx: 'word/document.xml', pptx: 'ppt/presentation.xml', xlsx: 'xl/workbook.xml' }[kind]
  const files = {
    '[Content_Types].xml': `<Types><Override PartName="/${main}" ContentType="${officeMimes[kind]}.main+xml"/></Types>`,
    '_rels/.rels': `<Relationships><Relationship Id="main" Target="${main}"/></Relationships>`,
  }
  if (kind === 'docx') files[main] = '<document><p><t>OFFICE_BROWSER_ORCHID 世界</t></p></document>'
  if (kind === 'pptx') {
    files[main] = '<presentation xmlns:r="r"><sldIdLst><sldId r:id="slide"/></sldIdLst></presentation>'
    files['ppt/_rels/presentation.xml.rels'] = '<Relationships><Relationship Id="slide" Target="slides/slide1.xml"/></Relationships>'
    files['ppt/slides/slide1.xml'] = '<sld><p><t>OFFICE_BROWSER_ORCHID 世界</t></p></sld>'
  }
  if (kind === 'xlsx') {
    files[main] = '<workbook xmlns:r="r"><sheets><sheet name="Budget" r:id="sheet"/></sheets></workbook>'
    files['xl/_rels/workbook.xml.rels'] = '<Relationships><Relationship Id="sheet" Target="worksheets/sheet1.xml"/></Relationships>'
    files['xl/worksheets/sheet1.xml'] = '<worksheet><row><c r="A1" t="inlineStr"><is><t>OFFICE_BROWSER_ORCHID 世界</t></is></c></row></worksheet>'
  }
  if (broken) files[main] = '<broken>'
  return { name: `notes.${kind}`, mimeType: officeMimes[kind], buffer: zip(files) }
}
