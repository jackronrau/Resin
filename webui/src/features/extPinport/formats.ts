export const PINPORT_EXPORT_NOTICE = "不支持 UDP，BitBrowser 中 WebRTC 应设为替换或禁用";
export const PINPORT_EXPORT_NOTICE_EN = "These ports do not support UDP. Set WebRTC in BitBrowser to Replace or Disable.";

const omit = "令牌为空时省略密码。";
const omitEn = "The password is omitted when the token is empty.";

export const PINPORT_EXPORT_FORMATS = [
  {
    name: "uri",
    extension: ".txt",
    description: `SOCKS5 URL。${omit}${PINPORT_EXPORT_NOTICE}。`,
    descriptionEn: `SOCKS5 URLs. ${omitEn} ${PINPORT_EXPORT_NOTICE_EN}`,
  },
  {
    name: "hpup",
    extension: ".txt",
    description: `主机和端口在前，认证信息在后。${omit}${PINPORT_EXPORT_NOTICE}。`,
    descriptionEn: `Host and port followed by credentials. ${omitEn} ${PINPORT_EXPORT_NOTICE_EN}`,
  },
  {
    name: "upahp",
    extension: ".txt",
    description: `认证信息在前，主机和端口在后。${omit}${PINPORT_EXPORT_NOTICE}。`,
    descriptionEn: `Credentials followed by host and port. ${omitEn} ${PINPORT_EXPORT_NOTICE_EN}`,
  },
  {
    name: "csv",
    extension: ".csv",
    description: `CSV 格式，令牌为空时 pass 列留空。${PINPORT_EXPORT_NOTICE}。`,
    descriptionEn: `CSV with an empty pass column when the token is empty. ${PINPORT_EXPORT_NOTICE_EN}`,
  },
  {
    name: "json",
    extension: ".json",
    description: `固定端口的 JSON 数组。${omit}${PINPORT_EXPORT_NOTICE}。`,
    descriptionEn: `JSON array of pinned ports. ${omitEn} ${PINPORT_EXPORT_NOTICE_EN}`,
  },
  {
    name: "bitbrowser",
    extension: ".txt",
    description: `BitBrowser 批量导入文本。${omit}${PINPORT_EXPORT_NOTICE}。`,
    descriptionEn: `BitBrowser bulk import lines. ${omitEn} ${PINPORT_EXPORT_NOTICE_EN}`,
  },
] as const;

export type PinportExportFormat = (typeof PINPORT_EXPORT_FORMATS)[number]["name"];
