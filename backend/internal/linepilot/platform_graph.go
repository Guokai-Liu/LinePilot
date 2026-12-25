package linepilot

import (
	"context"
	"net/http"
	"sort"
	"strings"
)

type GraphNode struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // item | order
	Label   string `json:"label"`
	ItemID  string `json:"item_id,omitempty"`
	OrderID string `json:"order_id,omitempty"`
	Depth   int    `json:"depth"`
}
type GraphEdge struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Relation string `json:"relation"`
	QtyPer   int    `json:"qty_per,omitempty"`
}
type ImpactGraph struct {
	VersionID string      `json:"version_id"`
	Root      string      `json:"root"`
	Direction string      `json:"direction"`
	Nodes     []GraphNode `json:"nodes"`
	Edges     []GraphEdge `json:"edges"`
	OrderIDs  []string    `json:"order_ids"`
	MaxDepth  int         `json:"max_depth_reached"`
	Note      string      `json:"note"`
}

func itemNameFor(d *WorkspaceData, id string) string {
	for _, it := range d.Items {
		if it.ItemID == id {
			if it.Name != "" {
				return it.Name
			}
			return id
		}
	}
	return id
}

// ImpactGraph traverses BOM adjacency in the requested direction. "upstream"
// follows child→parent (e.g. IC→MOD→CTRL-A→order), "downstream" follows
// parent→child. Reachability is candidate impact only, not a quantity result.
func ImpactGraphFor(d *WorkspaceData, root, direction string, maxDepth int) (*ImpactGraph, error) {
	root = strings.TrimSpace(root)
	direction = strings.ToLower(strings.TrimSpace(direction))
	if direction == "" {
		direction = "upstream"
	}
	if maxDepth <= 0 || maxDepth > 16 {
		maxDepth = 8
	}
	found := false
	for _, it := range d.Items {
		if it.ItemID == root {
			found = true
			break
		}
	}
	if !found {
		return nil, E(404, "item_not_found", "物料不存在："+root)
	}
	adj := map[string][]struct {
		to  string
		qty int
	}{}
	ordersByItem := map[string][]WorkDemand{}
	for _, o := range d.Orders {
		ordersByItem[o.ItemID] = append(ordersByItem[o.ItemID], o)
	}
	if direction == "upstream" {
		for _, b := range d.BOM {
			adj[b.ChildItem] = append(adj[b.ChildItem], struct {
				to  string
				qty int
			}{b.ParentItem, b.QtyPer})
		}
	} else {
		for _, b := range d.BOM {
			adj[b.ParentItem] = append(adj[b.ParentItem], struct {
				to  string
				qty int
			}{b.ChildItem, b.QtyPer})
		}
	}
	nodes := []GraphNode{{ID: "item:" + root, Kind: "item", Label: root + " " + itemNameFor(d, root), ItemID: root, Depth: 0}}
	seen := map[string]bool{"item:" + root: true}
	edges := []GraphEdge{}
	orderSet := map[string]bool{}
	maxd := 0
	type qn struct {
		id    string
		depth int
	}
	q := []qn{{root, 0}}
	for len(q) > 0 {
		cur := q[0]
		q = q[1:]
		if !seen["item:"+cur.id] {
			continue
		}
		for _, o := range ordersByItem[cur.id] {
			nid := "order:" + o.OrderID
			if !seen[nid] {
				seen[nid] = true
				nodes = append(nodes, GraphNode{ID: nid, Kind: "order", Label: o.OrderID + " · " + o.ItemID + " × " + itoa(o.Qty), OrderID: o.OrderID, ItemID: o.ItemID, Depth: cur.depth + 1})
				if cur.depth+1 > maxd {
					maxd = cur.depth + 1
				}
			}
			orderSet[o.OrderID] = true
			edges = append(edges, GraphEdge{From: "item:" + cur.id, To: nid, Relation: "demands", QtyPer: o.Qty})
		}
		if cur.depth >= maxDepth {
			continue
		}
		for _, e := range adj[cur.id] {
			nid := "item:" + e.to
			if !seen[nid] {
				seen[nid] = true
				nodes = append(nodes, GraphNode{ID: nid, Kind: "item", Label: e.to + " " + itemNameFor(d, e.to), ItemID: e.to, Depth: cur.depth + 1})
				if cur.depth+1 > maxd {
					maxd = cur.depth + 1
				}
				q = append(q, qn{e.to, cur.depth + 1})
			}
			edges = append(edges, GraphEdge{From: "item:" + cur.id, To: nid, Relation: map[bool]string{true: "component_of", false: "contains"}[direction == "upstream"], QtyPer: e.qty})
		}
	}
	orderIDs := make([]string, 0, len(orderSet))
	for id := range orderSet {
		orderIDs = append(orderIDs, id)
	}
	sort.Strings(orderIDs)
	// nodes stable by depth then kind/id; edges stable.
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].Depth != nodes[j].Depth {
			return nodes[i].Depth < nodes[j].Depth
		}
		return nodes[i].ID < nodes[j].ID
	})
	sort.SliceStable(edges, func(i, j int) bool {
		if edges[i].From != edges[j].From {
			return edges[i].From < edges[j].From
		}
		return edges[i].To < edges[j].To
	})
	return &ImpactGraph{VersionID: "", Root: root, Direction: direction, Nodes: nodes, Edges: edges, OrderIDs: orderIDs, MaxDepth: maxd, Note: "图可达仅表示候选影响，不代表实际延误数量或必然缺料；实际风险须由供给分配、排程和仿真计算。"}, nil
}
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	b := []byte{}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

func (s *Server) handleV2Impact(w http.ResponseWriter, r *http.Request, _ *User) {
	d, err := s.platform().LoadVersionData(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	g, err := ImpactGraphFor(d, r.URL.Query().Get("node"), r.URL.Query().Get("direction"), parseOptionalInt(r.URL.Query().Get("max_depth")))
	if err != nil {
		writeError(w, err)
		return
	}
	g.VersionID = r.PathValue("id")
	writeJSON(w, 200, g)
	_ = context.Background
}
func parseOptionalInt(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}
