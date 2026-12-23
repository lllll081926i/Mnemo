package dlengine

import (
	"encoding/json"
	"os"
)

func CheckpointProgress(localPath, resourceID string) (Progress, bool) {
	return checkpointProgress(localPath, resourceID, false)
}

// OwnedCheckpointProgress 仅迁移明确记录原始资源身份的旧断点。
func OwnedCheckpointProgress(localPath, resourceID string) (Progress, bool) {
	return checkpointProgress(localPath, resourceID, true)
}

func checkpointProgress(localPath, resourceID string, requireOwner bool) (Progress, bool) {
	info, err := os.Lstat(localPath + ".state.json")
	if err != nil || !info.Mode().IsRegular() {
		return Progress{}, false
	}
	data, err := os.ReadFile(localPath + ".state.json")
	if err != nil {
		return Progress{}, false
	}
	var saved state
	if json.Unmarshal(data, &saved) != nil || !validResumeProgress(saved) {
		return Progress{}, false
	}
	if (requireOwner || saved.ResourceHash != "") && (resourceID == "" || saved.ResourceHash != urlFingerprint(resourceID)) {
		return Progress{}, false
	}
	info, err = os.Lstat(localPath + ".part")
	if err != nil || !info.Mode().IsRegular() {
		return Progress{}, false
	}
	var downloaded int64
	if saved.Stream {
		if info.Size() < saved.StreamBytes {
			return Progress{}, false
		}
		downloaded = saved.StreamBytes
	} else {
		if info.Size() != saved.Total {
			return Progress{}, false
		}
		for chunk, done := range saved.Done {
			if done {
				downloaded += chunkLen(&saved, chunk)
			} else if len(saved.PartialBytes) > 0 {
				downloaded += saved.PartialBytes[chunk]
			}
		}
	}
	return Progress{Downloaded: downloaded, Total: saved.Total, Percent: percent(downloaded, saved.Total)}, true
}
