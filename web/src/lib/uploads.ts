// Uploading chat attachments (POST /nodes/{node}/attachments) and workspace
// files (POST /nodes/{node}/raw), and building URLs for stored attachments.

import { tr } from "~/lib/i18n";

export interface UploadedAttachment {
  id: string;
  name: string;
  mimeType: string;
  size: number;
}

export interface UploadedWorkspaceFile {
  path: string;
  size: number;
  mimeType: string;
}

export function attachmentUrl(nodeId: string, id: string, opts: { download?: boolean } = {}): string {
  return `/nodes/${nodeId}/attachments/${encodeURIComponent(id)}${opts.download ? "?download=1" : ""}`;
}

export function isImageMime(mimeType: string): boolean {
  return mimeType.toLowerCase().startsWith("image/");
}

export async function uploadAttachment(nodeId: string, file: File): Promise<UploadedAttachment> {
  const name = file.name || defaultName(file.type);
  const res = await fetch(`/nodes/${nodeId}/attachments?name=${encodeURIComponent(name)}`, {
    method: "POST",
    credentials: "same-origin",
    headers: file.type ? { "Content-Type": file.type } : undefined,
    body: file,
  });
  if (!res.ok) {
    throw new Error((await res.text()).trim() || tr("Upload failed ({0})", res.status));
  }
  return (await res.json()) as UploadedAttachment;
}

export async function uploadWorkspaceFile(
  nodeId: string,
  workspace: string,
  dir: string,
  file: File,
): Promise<UploadedWorkspaceFile> {
  const query = new URLSearchParams({ workspace, dir, name: file.name || defaultName(file.type) });
  const res = await fetch(`/nodes/${nodeId}/raw?${query}`, {
    method: "POST",
    credentials: "same-origin",
    headers: file.type ? { "Content-Type": file.type } : undefined,
    body: file,
  });
  if (!res.ok) {
    throw new Error((await res.text()).trim() || tr("Upload failed ({0})", res.status));
  }
  return (await res.json()) as UploadedWorkspaceFile;
}

/** Extracts files from a paste or drop event, naming unnamed clipboard images. */
export function transferFiles(data: DataTransfer | null): File[] {
  if (!data) return [];
  const files: File[] = [];
  if (data.items?.length) {
    for (const item of data.items) {
      if (item.kind !== "file") continue;
      const file = item.getAsFile();
      if (file) files.push(ensureName(file));
    }
    if (files.length > 0) return files;
  }
  for (const file of data.files ?? []) {
    files.push(ensureName(file));
  }
  return files;
}

function ensureName(file: File): File {
  if (file.name && file.name !== "image.png") return file;
  return new File([file], defaultName(file.type), { type: file.type, lastModified: file.lastModified });
}

function defaultName(mimeType: string): string {
  const now = new Date();
  const stamp = [
    String(now.getMonth() + 1).padStart(2, "0"),
    String(now.getDate()).padStart(2, "0"),
    "-",
    String(now.getHours()).padStart(2, "0"),
    String(now.getMinutes()).padStart(2, "0"),
    String(now.getSeconds()).padStart(2, "0"),
  ].join("");
  const ext = extOfMime(mimeType);
  return `${isImageMime(mimeType) ? "image" : "file"}-${stamp}${ext}`;
}

function extOfMime(mimeType: string): string {
  switch (mimeType.toLowerCase().split(";", 1)[0]?.trim()) {
    case "image/png":
      return ".png";
    case "image/jpeg":
      return ".jpg";
    case "image/gif":
      return ".gif";
    case "image/webp":
      return ".webp";
    case "image/bmp":
      return ".bmp";
    case "application/pdf":
      return ".pdf";
    case "text/plain":
      return ".txt";
    default:
      return "";
  }
}
