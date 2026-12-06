import type { SegmentFile } from "../types";

export interface ExportNotice {
  tone: "success" | "danger";
  title: string;
  savedPath?: string;
}

export interface ExportRecordingResult {
  cancelled?: boolean;
  notice?: ExportNotice;
}

/** Single frontend call site for POST /api/recordings/export (enforced by TestSingleRecordingExportCallSite). */
export async function exportRecordingSegment(
  seg: SegmentFile
): Promise<ExportRecordingResult> {
  try {
    const safeTime = seg.start_time.replace(/:/g, "");
    const suggestedName = `${seg.camera_name}_${seg.date}_${safeTime}.mp4`;
    const res = await fetch("/api/recordings/export", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        path: seg.rel_path,
        suggested_name: suggestedName,
      }),
    });
    const rawText = await res.text();
    let data: {
      ok?: boolean;
      cancelled?: boolean;
      path?: string;
      error?: string;
    } = {};
    try {
      data = JSON.parse(rawText) as typeof data;
    } catch {
      if (res.status === 404) {
        return {
          notice: {
            tone: "danger",
            title:
              "导出失败：当前运行的客户端程序尚未包含新版导出接口，请重启 FocusCamera 客户端后再试",
          },
        };
      }
      return {
        notice: {
          tone: "danger",
          title: `导出失败：服务端返回异常响应 (${res.status})`,
        },
      };
    }
    if (!res.ok || !data.ok) {
      return {
        notice: {
          tone: "danger",
          title: `导出失败：${data.error || "无法写入目标文件"}`,
        },
      };
    }
    if (data.cancelled) {
      return { cancelled: true };
    }
    if (data.path) {
      return {
        notice: {
          tone: "success",
          title: `已导出 MP4 至：${data.path}`,
          savedPath: data.path,
        },
      };
    }
    return {};
  } catch (err) {
    return {
      notice: {
        tone: "danger",
        title: `导出失败：${err instanceof Error ? err.message : "网络请求异常"}`,
      },
    };
  }
}

export async function deleteRecordingSegment(
  relPath: string
): Promise<{ deleted_path: string }> {
  const res = await fetch("/api/recordings/delete", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ path: relPath }),
  });
  const rawText = await res.text();
  let data: {
    ok?: boolean;
    deleted_path?: string;
    error?: string;
  } = {};
  try {
    data = JSON.parse(rawText) as typeof data;
  } catch {
    throw new Error(rawText.trim() || `删除录像失败 (HTTP ${res.status})`);
  }
  if (!res.ok || !data.ok) {
    if (res.status === 409) {
      throw new Error(data.error || "当前录像分片正在实时写入，无法删除");
    }
    if (res.status === 404) {
      throw new Error("录像文件不存在或已被清理");
    }
    throw new Error(data.error || `删除录像失败 (HTTP ${res.status})`);
  }
  return { deleted_path: data.deleted_path || relPath };
}
