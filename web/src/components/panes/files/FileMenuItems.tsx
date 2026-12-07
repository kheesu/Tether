import { ClipboardCopyIcon, CopyIcon, DownloadIcon, UploadIcon } from "lucide-react";

import type { Workspace } from "@trizano/proto/node/v1/workspace";

import { absolutePath, download, rawUrl } from "~/components/panes/files/files";
import { copyText } from "~/components/session/SessionActions";
import { MenuItem } from "~/components/ui/menu";
import { editorOf, openIn, useCanOpenIn } from "~/lib/openIn";
import { useSetting } from "~/lib/settings";
import { useNode } from "~/state/store";
import { tr, trx } from "~/lib/i18n";

/** What can be done with a file or folder from its menus: open it in the editor, copy its path, download or upload. */
export function FileMenuItems(props: {
  nodeId: string;
  workspace: Workspace;
  path: string;
  directory?: boolean;
  line?: number;
  onUpload?: () => void;
}) {
  const { nodeId, workspace, path, directory = false, onUpload } = props;
  const node = useNode(nodeId)!.node;
  const editor = editorOf(useSetting("editor"));
  const canOpenIn = useCanOpenIn();
  const absolute = absolutePath(workspace, path);
  return (
    <>
      {directory && onUpload && (
        <MenuItem onClick={onUpload}>
          <UploadIcon />{tr("Upload files to this directory")}</MenuItem>
      )}
      {canOpenIn && (
        <MenuItem onClick={() => openIn(editor.id, node, absolute, { line: props.line, directory })}>
          <editor.icon className="size-4" />{trx("Open in {0}", editor.title)}</MenuItem>
      )}
      <MenuItem onClick={() => void copyText(absolute, tr("Path copied"))}>
        <CopyIcon />{tr("Copy path")}</MenuItem>
      {path !== "" && (
        <MenuItem onClick={() => void copyText(path, tr("Relative path copied"))}>
          <ClipboardCopyIcon />{tr("Copy relative path")}</MenuItem>
      )}
      {!directory && (
        <MenuItem onClick={() => download(rawUrl(nodeId, workspace.name, path, { download: true }))}>
          <DownloadIcon />{tr("Download")}</MenuItem>
      )}
    </>
  );
}
