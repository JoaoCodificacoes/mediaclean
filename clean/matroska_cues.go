package clean

import (
	"fmt"
)

// writeCues rebuilds the Cues. Cluster references are offsets, so each one is
// written as eight bytes and filled in once every cluster has its new offset.
// Cue points that point at a cluster the file does not have are dropped. The
// relative position inside a cluster is dropped too: it counts the cluster's
// children, which the cleaner changes, and the cluster position alone is
// enough to seek.
func (st *mkvState) writeCues(c ebmlElement) error {
	body, pats, err := st.cuesBody(c.body)
	if err != nil {
		return err
	}
	st.positions[mkvCues] = uint64(len(st.body))
	st.emit(mkvCues, body, pats)
	return nil
}

// cuesBody filters the CuePoints of a Cues element.
func (st *mkvState) cuesBody(b []byte) ([]byte, []mkvPatch, error) {
	kids, err := mkvChildren(st.j, b, 0)
	if err != nil {
		return nil, nil, err
	}
	var out []byte
	var pats []mkvPatch
	for _, k := range kids {
		if k.id != mkvCuePoint {
			st.removeUnknownCue("Matroska Cues", k.id)
			continue
		}
		body, bp, ok, err := st.cuePoint(k.body)
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			st.j.remove(KindStructure, "Matroska cue point with no usable cluster", 1)
			continue
		}
		out, pats = appendChild(out, pats, mkvCuePoint, body, bp)
	}
	return out, pats, nil
}

// cuePoint filters one CuePoint. It reports whether any position survived.
func (st *mkvState) cuePoint(b []byte) ([]byte, []mkvPatch, bool, error) {
	kids, err := mkvChildren(st.j, b, 0)
	if err != nil {
		return nil, nil, false, err
	}
	var out []byte
	var pats []mkvPatch
	kept := false
	for _, k := range kids {
		switch k.id {
		case mkvCueTime:
			out, pats = appendChild(out, pats, k.id, k.body, nil)
		case mkvCueTrackPos:
			body, bp, ok, err := st.cueTrackPositions(k.body)
			if err != nil {
				return nil, nil, false, err
			}
			if !ok {
				st.j.remove(KindStructure, "Matroska cue to a missing cluster", 1)
				continue
			}
			kept = true
			out, pats = appendChild(out, pats, k.id, body, bp)
		default:
			st.removeUnknownCue("Matroska CuePoint", k.id)
		}
	}
	return out, pats, kept, nil
}

// cueTrackPositions filters one CueTrackPositions. It is not usable when its
// cluster is not in the file.
func (st *mkvState) cueTrackPositions(b []byte) ([]byte, []mkvPatch, bool, error) {
	kids, err := mkvChildren(st.j, b, 0)
	if err != nil {
		return nil, nil, false, err
	}
	var out []byte
	var pats []mkvPatch
	hasCluster := false
	for _, k := range kids {
		switch k.id {
		case mkvCueTrack, 0xB2, 0x5378, 0xEA:
			out, pats = appendChild(out, pats, k.id, k.body, nil)
		case mkvCueClusterPos:
			v, ok := ebmlUint(k.body)
			if !ok || !st.oldClusters[v] {
				return nil, nil, false, nil
			}
			hasCluster = true
			out, pats = appendChild(out, pats, k.id, make([]byte, 8), []mkvPatch{{at: 0, old: v}})
		case mkvCueRelative:
			st.j.remove(KindStructure, "Matroska cue relative position", 1)
		case mkvCueReference:
			body, bp, ok, err := st.cueReference(k.body)
			if err != nil {
				return nil, nil, false, err
			}
			if !ok {
				st.j.remove(KindStructure, "Matroska cue reference to a missing cluster", 1)
				continue
			}
			out, pats = appendChild(out, pats, k.id, body, bp)
		default:
			st.removeUnknownCue("Matroska CueTrackPositions", k.id)
		}
	}
	return out, pats, hasCluster, nil
}

// cueReference filters one CueReference. It needs a cluster that exists.
func (st *mkvState) cueReference(b []byte) ([]byte, []mkvPatch, bool, error) {
	kids, err := mkvChildren(st.j, b, 0)
	if err != nil {
		return nil, nil, false, err
	}
	var out []byte
	var pats []mkvPatch
	hasCluster := false
	for _, k := range kids {
		switch k.id {
		case 0x96, 0x535F, 0xEB:
			out, pats = appendChild(out, pats, k.id, k.body, nil)
		case mkvCueRefCluster:
			v, ok := ebmlUint(k.body)
			if !ok || !st.oldClusters[v] {
				return nil, nil, false, nil
			}
			hasCluster = true
			out, pats = appendChild(out, pats, k.id, make([]byte, 8), []mkvPatch{{at: 0, old: v}})
		default:
			st.removeUnknownCue("Matroska CueReference", k.id)
		}
	}
	return out, pats, hasCluster, nil
}

// removeUnknownCue reports an element inside Cues that the cleaner does not
// keep. Void and CRC-32 are padding; anything else is unknown.
func (st *mkvState) removeUnknownCue(where string, id uint32) {
	switch id {
	case mkvVoid, mkvCRC32:
		st.j.remove(KindPadding, where+" "+mkvNodeName(mkvNode{}, id), 1)
	default:
		st.j.remove(KindUnknownBlock, fmt.Sprintf("%s element %X", where, id), 1)
	}
}
