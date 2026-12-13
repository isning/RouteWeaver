package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/danielgtaylor/huma/v2"
	"net/http"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
	"sort"
	"strings"
)

type NodeInput struct {
	IfNoneMatch                 string `header:"If-None-Match" required:"false" doc:"Use a single * to create only when the node ID is absent."`
	Body                        domain.Node
	createOnly                  bool
	invalidCreationPrecondition bool
}

// Resolve keeps empty, repeated and list-valued headers from becoming upserts.
func (in *NodeInput) Resolve(ctx huma.Context) []error {
	count := 0
	valid := true
	ctx.EachHeader(func(name, value string) {
		if strings.EqualFold(name, "If-None-Match") {
			count++
			valid = valid && strings.Trim(value, " \t") == "*"
		}
	})
	in.createOnly = count > 0
	in.invalidCreationPrecondition = count > 0 && (count != 1 || !valid)
	return nil
}

type nodeCreationError struct {
	*huma.ErrorModel
	Code string `json:"code"`
}

func nodeCreationFailure(status int, code, detail string) error {
	return &nodeCreationError{ErrorModel: &huma.ErrorModel{Status: status, Title: http.StatusText(status), Detail: detail}, Code: code}
}

type NodeUpdate struct {
	ID   string `path:"id"`
	Body domain.Node
}
type NodeOutput struct{ Body domain.Node }
type UserInput struct {
	IfNoneMatch                 string `header:"If-None-Match" required:"false" doc:"Use a single * to create only when the user ID is absent."`
	Body                        domain.User
	createOnly                  bool
	invalidCreationPrecondition bool
}

// Resolve inspects every header value: Header/Get alone cannot distinguish a
// missing header from an empty one, or reject duplicate conditional headers.
func (in *UserInput) Resolve(ctx huma.Context) []error {
	count := 0
	valid := true
	ctx.EachHeader(func(name, value string) {
		if strings.EqualFold(name, "If-None-Match") {
			count++
			valid = valid && strings.Trim(value, " \t") == "*"
		}
	})
	in.createOnly = count > 0
	in.invalidCreationPrecondition = count > 0 && (count != 1 || !valid)
	return nil
}

type userCreationError struct {
	*huma.ErrorModel
	Code string `json:"code"`
}

func userCreationFailure(status int, code, detail string) error {
	return &userCreationError{ErrorModel: &huma.ErrorModel{Status: status, Title: http.StatusText(status), Detail: detail}, Code: code}
}

type UserUpdate struct {
	ID   string `path:"id"`
	Body domain.User
}
type UserOutput struct{ Body domain.User }
type RouteInput struct{ Body domain.Route }
type RouteUpdate struct {
	ID   string `path:"id"`
	Body domain.Route
}
type RouteOutput struct{ Body domain.Route }

func registerCRUD(api huma.API, s *store.Store, registry *render.Registry) {
	putNode := func(v domain.Node) (*NodeOutput, error) {
		var existingRaw json.RawMessage
		var expected any
		if err := s.Get("nodes", v.ID, &existingRaw); err == nil {
			expected = existingRaw
			if v.Outbound != nil {
				var existing domain.Node
				if err := json.Unmarshal(existingRaw, &existing); err != nil {
					return nil, huma.Error500InternalServerError("cannot decode existing node")
				}
				v = preserveNodeOutboundSecrets(existing, v)
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, huma.Error500InternalServerError("cannot load node")
		}
		if e := domain.ValidateNode(v); e != nil {
			return nil, huma.Error400BadRequest(e.Error())
		}
		v.Status = "unregistered"
		if e := s.CompareAndPutRecords(
			[]store.RecordCompare{{Kind: "nodes", ID: v.ID, Expected: expected}},
			[]store.RecordWrite{{Kind: "nodes", ID: v.ID, Value: v}},
		); e != nil {
			if errors.Is(e, store.ErrConflict) {
				return nil, huma.Error409Conflict("node modified concurrently; reload and retry")
			}
			return nil, huma.Error500InternalServerError(e.Error())
		}
		v = redactNodeRecord(v)
		return &NodeOutput{Body: v}, nil
	}
	putUser := func(v domain.User) (*UserOutput, error) {
		if e := s.PutUser(v); e != nil {
			return nil, huma.Error400BadRequest(e.Error())
		}
		st, err := s.State()
		if err != nil {
			return nil, huma.Error500InternalServerError("cannot load state")
		}
		for _, u := range st.Users {
			if u.ID == v.ID {
				return &UserOutput{Body: u}, nil
			}
		}
		return nil, huma.Error500InternalServerError("saved user unavailable")
	}
	putRoute := func(v domain.Route) (*RouteOutput, error) {
		known := false
		for _, c := range registry.Capabilities() {
			known = known || c.ID == v.Engine
		}
		if !known {
			return nil, huma.Error400BadRequest("unknown renderer")
		}
		if e := s.PutRoute(v); e != nil {
			return nil, huma.Error400BadRequest(e.Error())
		}
		return &RouteOutput{Body: v}, nil
	}
	huma.Get(api, "/nodes", func(ctx context.Context, in *struct{}) (*struct{ Body []any }, error) {
		raws, err := s.List("nodes")
		if err != nil {
			return nil, huma.Error500InternalServerError("cannot list nodes")
		}
		nodes := make([]domain.Node, 0, len(raws))
		for _, raw := range raws {
			var n domain.Node
			if json.Unmarshal(raw, &n) == nil && n.ID != "" {
				nodes = append(nodes, n)
			}
		}
		sort.Slice(nodes, func(i, j int) bool {
			if nodes[i].Name != nodes[j].Name {
				return nodes[i].Name < nodes[j].Name
			}
			return nodes[i].ID < nodes[j].ID
		})
		out := make([]any, 0, len(nodes))
		for _, n := range nodes {
			out = append(out, redactNodeView(n))
		}
		return &struct{ Body []any }{Body: out}, nil
	})
	huma.Get(api, "/nodes/{id}/reveal", func(ctx context.Context, in *IDInput) (*struct {
		CacheControl string `header:"Cache-Control"`
		Body         domain.Node
	}, error) {
		var n domain.Node
		if err := s.Get("nodes", in.ID, &n); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil, huma.Error404NotFound("not found")
			}
			return nil, huma.Error500InternalServerError("cannot load node")
		}
		if actor, ok := ctx.Value(principalKey{}).(principal); ok {
			if err := s.Audit(actor.Account.ID, "inventory.secret-revealed", "nodes/"+in.ID); err != nil {
				return nil, huma.Error503ServiceUnavailable("required audit unavailable")
			}
		}
		return &struct {
			CacheControl string `header:"Cache-Control"`
			Body         domain.Node
		}{CacheControl: "no-store", Body: n}, nil
	})
	huma.Post(api, "/nodes", func(ctx context.Context, in *NodeInput) (*NodeOutput, error) {
		if in.invalidCreationPrecondition {
			return nil, nodeCreationFailure(http.StatusBadRequest, "NODE_CREATION_PRECONDITION_INVALID", "node creation requires a single If-None-Match: * precondition")
		}
		if !in.createOnly {
			return putNode(in.Body)
		}
		v, err := s.CreateNode(in.Body)
		if errors.Is(err, store.ErrNodeExists) {
			return nil, nodeCreationFailure(http.StatusPreconditionFailed, "NODE_CREATION_CONFLICT", "node already exists; review the saved node before continuing")
		}
		if errors.Is(err, store.ErrInvalidNodeInput) {
			return nil, nodeCreationFailure(http.StatusBadRequest, "NODE_CREATION_INVALID", "valid node connection settings required")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("cannot create node")
		}
		v = redactNodeRecord(v)
		return &NodeOutput{Body: v}, nil
	})
	huma.Put(api, "/nodes/{id}", func(ctx context.Context, in *NodeUpdate) (*NodeOutput, error) {
		if in.ID != in.Body.ID {
			return nil, huma.Error400BadRequest("id mismatch")
		}
		return putNode(in.Body)
	})
	huma.Post(api, "/users", func(ctx context.Context, in *UserInput) (*UserOutput, error) {
		if in.invalidCreationPrecondition {
			return nil, userCreationFailure(http.StatusBadRequest, "USER_CREATION_PRECONDITION_INVALID", "user creation requires a single If-None-Match: * precondition")
		}
		if !in.createOnly {
			return putUser(in.Body)
		}
		v, err := s.CreateUser(in.Body)
		if errors.Is(err, store.ErrUserExists) {
			return nil, userCreationFailure(http.StatusPreconditionFailed, "USER_CREATION_CONFLICT", "user already exists; review the saved user before continuing")
		}
		if errors.Is(err, store.ErrInvalidUserInput) {
			return nil, userCreationFailure(http.StatusBadRequest, "USER_CREATION_INVALID", err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("cannot create user")
		}
		return &UserOutput{Body: v}, nil
	})
	huma.Put(api, "/users/{id}", func(ctx context.Context, in *UserUpdate) (*UserOutput, error) {
		if in.ID != in.Body.ID {
			return nil, huma.Error400BadRequest("id mismatch")
		}
		return putUser(in.Body)
	})
	huma.Post(api, "/routes", func(ctx context.Context, in *RouteInput) (*RouteOutput, error) { return putRoute(in.Body) })
	huma.Put(api, "/routes/{id}", func(ctx context.Context, in *RouteUpdate) (*RouteOutput, error) {
		if in.ID != in.Body.ID {
			return nil, huma.Error400BadRequest("id mismatch")
		}
		return putRoute(in.Body)
	})
	for _, kind := range []string{"nodes", "users", "routes"} {
		kind := kind
		huma.Delete(api, "/"+kind+"/{id}", func(ctx context.Context, in *IDInput) (*MessageOutput, error) {
			if kind == "nodes" {
				var nodeRaw json.RawMessage
				if err := s.Get("nodes", in.ID, &nodeRaw); err != nil {
					if errors.Is(err, store.ErrNotFound) {
						return nil, huma.Error404NotFound("not found")
					}
					return nil, huma.Error500InternalServerError("cannot load node")
				}
				compares := []store.RecordCompare{{Kind: "nodes", ID: in.ID, Expected: nodeRaw}}
				var sets []store.RecordSetCompare

				routeRaws, err := s.List("routes")
				if err != nil {
					return nil, huma.Error500InternalServerError("cannot check routes")
				}
				routeIDs := make([]string, 0, len(routeRaws))
				for _, raw := range routeRaws {
					var rt domain.Route
					if err := json.Unmarshal(raw, &rt); err != nil {
						return nil, huma.Error500InternalServerError("cannot decode route")
					}
					if rt.ID != "" {
						routeIDs = append(routeIDs, rt.ID)
						compares = append(compares, store.RecordCompare{Kind: "routes", ID: rt.ID, Expected: raw})
					}
					for _, ref := range rt.Hops {
						if ref == in.ID {
							return nil, huma.Error409Conflict(fmt.Sprintf("resource is referenced by route %s", rt.ID))
						}
					}
				}
				sets = append(sets, store.RecordSetCompare{Kind: "routes", IDs: routeIDs})

				pathRaws, err := s.List("forwarding-paths")
				if err != nil {
					return nil, huma.Error500InternalServerError("cannot check forwarding paths")
				}
				pathIDs := make([]string, 0, len(pathRaws))
				for _, raw := range pathRaws {
					var fp domain.ForwardingPath
					if err := json.Unmarshal(raw, &fp); err != nil {
						return nil, huma.Error500InternalServerError("cannot decode forwarding path")
					}
					if fp.ID != "" {
						pathIDs = append(pathIDs, fp.ID)
						compares = append(compares, store.RecordCompare{Kind: "forwarding-paths", ID: fp.ID, Expected: raw})
					}
					for _, hop := range fp.Hops {
						if hop.ConnectorID == in.ID || hop.DefaultAction.Ref == in.ID {
							return nil, huma.Error409Conflict(fmt.Sprintf("此连接端点正被线路「%s」使用，请先从线路移除后再删除", fp.Name))
						}
						for _, rule := range hop.Rules {
							if rule.Action.Ref == in.ID {
								return nil, huma.Error409Conflict(fmt.Sprintf("此连接端点正被线路「%s」的分流规则使用，请先移除后再删除", fp.Name))
							}
						}
						for _, bal := range hop.Balancers {
							for _, cid := range bal.ConnectorIDs {
								if cid == in.ID {
									return nil, huma.Error409Conflict(fmt.Sprintf("此连接端点正被线路「%s」的负载均衡组使用，请先移除后再删除", fp.Name))
								}
							}
							if bal.FallbackID == in.ID {
								return nil, huma.Error409Conflict(fmt.Sprintf("此连接端点正被线路「%s」的负载均衡回退使用，请先移除后再删除", fp.Name))
							}
						}
						for _, conn := range hop.Connectors {
							if conn.Via == in.ID {
								return nil, huma.Error409Conflict(fmt.Sprintf("此连接端点正被线路「%s」的前置代理链使用，请先移除后再删除", fp.Name))
							}
						}
					}
				}
				sets = append(sets, store.RecordSetCompare{Kind: "forwarding-paths", IDs: pathIDs})

				nodeRaws, err := s.List("nodes")
				if err != nil {
					return nil, huma.Error500InternalServerError("cannot check nodes")
				}
				nodeIDs := make([]string, 0, len(nodeRaws))
				for _, raw := range nodeRaws {
					var n domain.Node
					if err := json.Unmarshal(raw, &n); err != nil {
						return nil, huma.Error500InternalServerError("cannot decode node")
					}
					if n.ID != "" {
						nodeIDs = append(nodeIDs, n.ID)
						if n.ID != in.ID {
							compares = append(compares, store.RecordCompare{Kind: "nodes", ID: n.ID, Expected: raw})
						}
					}
					if n.ID != in.ID && n.Outbound != nil && n.Outbound.Via == in.ID {
						return nil, huma.Error409Conflict(fmt.Sprintf("此连接端点正被连接端点「%s」用作前置代理，请先移除后再删除", n.Name))
					}
				}
				sets = append(sets, store.RecordSetCompare{Kind: "nodes", IDs: nodeIDs})

				depRaws, err := s.List("server-deployments")
				if err != nil {
					return nil, huma.Error500InternalServerError("cannot check server deployments")
				}
				depIDs := make([]string, 0, len(depRaws))
				for _, raw := range depRaws {
					var dep ServerDeployment
					if err := json.Unmarshal(raw, &dep); err != nil {
						return nil, huma.Error500InternalServerError("cannot decode server deployment")
					}
					if dep.ID != "" {
						depIDs = append(depIDs, dep.ID)
						compares = append(compares, store.RecordCompare{Kind: "server-deployments", ID: dep.ID, Expected: raw})
					}
					for _, prog := range dep.IR.Programs {
						if prog.DefaultAction.Ref == in.ID {
							return nil, huma.Error409Conflict(fmt.Sprintf("此连接端点正被部署「%s」使用，请先移除并重新下发后再删除", dep.Name))
						}
						for _, rule := range prog.Rules {
							if rule.Action.Ref == in.ID {
								return nil, huma.Error409Conflict(fmt.Sprintf("此连接端点正被部署「%s」的分流规则使用，请先移除并重新下发后再删除", dep.Name))
							}
						}
						for _, bal := range prog.Balancers {
							for _, cid := range bal.ConnectorIDs {
								if cid == in.ID {
									return nil, huma.Error409Conflict(fmt.Sprintf("此连接端点正被部署「%s」的负载均衡组使用，请先移除并重新下发后再删除", dep.Name))
								}
							}
							if bal.FallbackID == in.ID {
								return nil, huma.Error409Conflict(fmt.Sprintf("此连接端点正被部署「%s」的负载均衡回退使用，请先移除并重新下发后再删除", dep.Name))
							}
						}
						for _, conn := range prog.Connectors {
							if conn.ID == in.ID || conn.Via == in.ID {
								return nil, huma.Error409Conflict(fmt.Sprintf("此连接端点正被部署「%s」的出站连接器使用，请先移除并重新下发后再删除", dep.Name))
							}
						}
					}
				}
				sets = append(sets, store.RecordSetCompare{Kind: "server-deployments", IDs: depIDs})

				if e := s.CompareSetsAndRemoveRecords([]store.RecordDelete{{Kind: "nodes", ID: in.ID}}, compares, sets); e != nil {
					if errors.Is(e, store.ErrNotFound) {
						return nil, huma.Error404NotFound("not found")
					}
					if errors.Is(e, store.ErrConflict) {
						return nil, huma.Error409Conflict("node or referencing paths changed concurrently; retry")
					}
					return nil, huma.Error500InternalServerError(e.Error())
				}
			} else if e := s.Delete(kind, in.ID); e != nil {
				if errors.Is(e, store.ErrNotFound) {
					return nil, huma.Error404NotFound("not found")
				}
				return nil, huma.Error409Conflict(e.Error())
			}
			out := &MessageOutput{}
			out.Body.OK = true
			return out, nil
		})
	}
}
