package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/danielgtaylor/huma/v2"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
	"sort"
	"strings"
)

type NodeInput struct {
	IfNoneMatch string `header:"If-None-Match" required:"false"`
	Body        domain.Node
}

type NodeUpdate struct {
	ID   string `path:"id"`
	Body domain.Node
}
type NodeOutput struct{ Body domain.Node }
type UserInput struct {
	IfNoneMatch string `header:"If-None-Match" required:"false"`
	Body        domain.User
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

func isStoreInternalError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, sql.ErrConnDone) || errors.Is(err, sql.ErrTxDone) {
		return true
	}
	var syntaxErr *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &syntaxErr) || errors.As(err, &typeErr) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "sql:") ||
		strings.Contains(lower, "sqlite") ||
		strings.Contains(lower, "database ")
}

func registerCRUD(api huma.API, s *store.Store, registry *render.Registry) {
	putNode := func(v domain.Node) (*NodeOutput, error) {
		var existingRaw json.RawMessage
		if err := s.Get("nodes", v.ID, &existingRaw); err == nil {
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
		if e := s.Put("nodes", v.ID, v); e != nil {
			return nil, huma.Error500InternalServerError("cannot save node")
		}
		v = redactNodeRecord(v)
		return &NodeOutput{Body: v}, nil
	}
	putUser := func(v domain.User) (*UserOutput, error) {
		if e := s.PutUser(v); e != nil {
			if errors.Is(e, store.ErrInvalidUserInput) {
				return nil, huma.Error400BadRequest(e.Error())
			}
			return nil, huma.Error500InternalServerError("cannot save user")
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
			if isStoreInternalError(e) {
				return nil, huma.Error500InternalServerError("cannot save route")
			}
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
		return putNode(in.Body)
	})
	huma.Put(api, "/nodes/{id}", func(ctx context.Context, in *NodeUpdate) (*NodeOutput, error) {
		if in.ID != in.Body.ID {
			return nil, huma.Error400BadRequest("id mismatch")
		}
		return putNode(in.Body)
	})
	huma.Post(api, "/users", func(ctx context.Context, in *UserInput) (*UserOutput, error) {
		return putUser(in.Body)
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
				routeRaws, err := s.List("routes")
				if err != nil {
					return nil, huma.Error500InternalServerError("cannot check routes")
				}
				for _, raw := range routeRaws {
					var rt domain.Route
					if err := json.Unmarshal(raw, &rt); err != nil {
						return nil, huma.Error500InternalServerError("cannot decode route")
					}
					for _, ref := range rt.Hops {
						if ref == in.ID {
							return nil, huma.Error409Conflict(fmt.Sprintf("resource is referenced by route %s", rt.ID))
						}
					}
				}

				pathRaws, err := s.List("forwarding-paths")
				if err != nil {
					return nil, huma.Error500InternalServerError("cannot check forwarding paths")
				}
				for _, raw := range pathRaws {
					var fp domain.ForwardingPath
					if err := json.Unmarshal(raw, &fp); err != nil {
						return nil, huma.Error500InternalServerError("cannot decode forwarding path")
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

				nodeRaws, err := s.List("nodes")
				if err != nil {
					return nil, huma.Error500InternalServerError("cannot check nodes")
				}
				for _, raw := range nodeRaws {
					var n domain.Node
					if err := json.Unmarshal(raw, &n); err != nil {
						return nil, huma.Error500InternalServerError("cannot decode node")
					}
					if n.ID != in.ID && n.Outbound != nil && n.Outbound.Via == in.ID {
						return nil, huma.Error409Conflict(fmt.Sprintf("此连接端点正被连接端点「%s」用作前置代理，请先移除后再删除", n.Name))
					}
				}

				depRaws, err := s.List("server-deployments")
				if err != nil {
					return nil, huma.Error500InternalServerError("cannot check server deployments")
				}
				for _, raw := range depRaws {
					var dep ServerDeployment
					if err := json.Unmarshal(raw, &dep); err != nil {
						return nil, huma.Error500InternalServerError("cannot decode server deployment")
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

				if e := s.Remove("nodes", in.ID); e != nil {
					if errors.Is(e, store.ErrNotFound) {
						return nil, huma.Error404NotFound("not found")
					}
					return nil, huma.Error500InternalServerError("cannot remove node")
				}
			} else if e := s.Delete(kind, in.ID); e != nil {
				if errors.Is(e, store.ErrNotFound) {
					return nil, huma.Error404NotFound("not found")
				}
				if isStoreInternalError(e) {
					return nil, huma.Error500InternalServerError("cannot remove resource")
				}
				return nil, huma.Error409Conflict(e.Error())
			}
			out := &MessageOutput{}
			out.Body.OK = true
			return out, nil
		})
	}
}
