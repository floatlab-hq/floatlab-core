package ipc

type HeldSnapshotPayload struct {
	Dataset    string `json:"dataset"`
	DestNodeID string `json:"dest_node_id"`
}

type InspectReplicaPayload struct {
	Dataset      string `json:"dataset"`
	SourceNodeID string `json:"source_node_id"`
	Snapshot     string `json:"snapshot"`
}
