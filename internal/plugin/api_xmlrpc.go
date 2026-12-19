package plugin

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moejs"
)

type xmlNode struct {
	XMLName  xml.Name
	Text     string    `xml:",chardata"`
	Children []xmlNode `xml:",any"`
}

func (n xmlNode) child(name string) (xmlNode, bool) {
	for _, v := range n.Children {
		if v.XMLName.Local == name {
			return v, true
		}
	}
	return xmlNode{}, false
}
func xmlValue(e *xml.Encoder, v any, depth int) error {
	if depth > 64 {
		return errors.New("XML-RPC nesting too deep")
	}
	start := xml.StartElement{Name: xml.Name{Local: "value"}}
	if err := e.EncodeToken(start); err != nil {
		return err
	}
	scalar := func(tag, text string) error {
		return e.EncodeElement(text, xml.StartElement{Name: xml.Name{Local: tag}})
	}
	var err error
	switch x := v.(type) {
	case nil:
		err = e.EncodeElement("", xml.StartElement{Name: xml.Name{Local: "nil"}})
	case string:
		err = scalar("string", x)
	case bool:
		if x {
			err = scalar("boolean", "1")
		} else {
			err = scalar("boolean", "0")
		}
	case int64:
		err = scalar("i8", strconv.FormatInt(x, 10))
	case float64:
		err = scalar("double", strconv.FormatFloat(x, 'g', -1, 64))
	case []any:
		a := xml.StartElement{Name: xml.Name{Local: "array"}}
		d := xml.StartElement{Name: xml.Name{Local: "data"}}
		err = e.EncodeToken(a)
		if err == nil {
			err = e.EncodeToken(d)
		}
		for _, v := range x {
			if err == nil {
				err = xmlValue(e, v, depth+1)
			}
		}
		if err == nil {
			err = e.EncodeToken(d.End())
		}
		if err == nil {
			err = e.EncodeToken(a.End())
		}
	case map[string]any:
		s := xml.StartElement{Name: xml.Name{Local: "struct"}}
		err = e.EncodeToken(s)
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if err != nil {
				break
			}
			m := xml.StartElement{Name: xml.Name{Local: "member"}}
			err = e.EncodeToken(m)
			if err == nil {
				err = scalar("name", k)
			}
			if err == nil {
				err = xmlValue(e, x[k], depth+1)
			}
			if err == nil {
				err = e.EncodeToken(m.End())
			}
		}
		if err == nil {
			err = e.EncodeToken(s.End())
		}
	default:
		return fmt.Errorf("unsupported XML-RPC value %T", v)
	}
	if err != nil {
		return err
	}
	return e.EncodeToken(start.End())
}
func decodeXMLValue(n xmlNode, depth int) (any, error) {
	if depth > 64 {
		return nil, errors.New("XML-RPC nesting too deep")
	}
	if len(n.Children) == 0 {
		return n.Text, nil
	}
	v := n.Children[0]
	switch v.XMLName.Local {
	case "string", "dateTime.iso8601", "base64":
		return v.Text, nil
	case "int", "i4", "i8":
		return strconv.ParseInt(strings.TrimSpace(v.Text), 10, 64)
	case "double":
		return strconv.ParseFloat(strings.TrimSpace(v.Text), 64)
	case "boolean":
		return strings.TrimSpace(v.Text) == "1", nil
	case "nil":
		return nil, nil
	case "array":
		data, ok := v.child("data")
		if !ok {
			return nil, errors.New("missing XML-RPC array data")
		}
		out := []any{}
		for _, c := range data.Children {
			if c.XMLName.Local != "value" {
				continue
			}
			x, e := decodeXMLValue(c, depth+1)
			if e != nil {
				return nil, e
			}
			out = append(out, x)
		}
		return out, nil
	case "struct":
		out := map[string]any{}
		for _, member := range v.Children {
			key, k := member.child("name")
			value, ok := member.child("value")
			if !k || !ok {
				return nil, errors.New("invalid XML-RPC member")
			}
			x, e := decodeXMLValue(value, depth+1)
			if e != nil {
				return nil, e
			}
			out[key.Text] = x
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported XML-RPC type %s", v.XMLName.Local)
	}
}
func (i *PluginInstance) xmlrpcAPI(target string) (moejs.Value, error) {
	if !i.opts.Manifest.AllowsNetwork(target) {
		return moejs.Undefined(), errors.New("network request not permitted")
	}
	return i.rt.FromGo(map[string]any{"call": moejs.NativeFunc(func(_ *moejs.Realm, _ moejs.Value, a []moejs.Value) (moejs.Value, error) {
		method := moejs.Arg(a, 0).String()
		v, err := i.rt.ToGo(moejs.Arg(a, 1))
		if err != nil {
			return moejs.Undefined(), err
		}
		args, ok := v.([]any)
		if !ok {
			return moejs.Undefined(), errors.New("XML-RPC arguments must be an array")
		}
		var body bytes.Buffer
		enc := xml.NewEncoder(&body)
		start := xml.StartElement{Name: xml.Name{Local: "methodCall"}}
		_ = enc.EncodeToken(start)
		_ = enc.EncodeElement(method, xml.StartElement{Name: xml.Name{Local: "methodName"}})
		params := xml.StartElement{Name: xml.Name{Local: "params"}}
		_ = enc.EncodeToken(params)
		for _, arg := range args {
			p := xml.StartElement{Name: xml.Name{Local: "param"}}
			if err = enc.EncodeToken(p); err == nil {
				err = xmlValue(enc, arg, 0)
			}
			if err == nil {
				err = enc.EncodeToken(p.End())
			}
			if err != nil {
				return moejs.Undefined(), err
			}
		}
		_ = enc.EncodeToken(params.End())
		_ = enc.EncodeToken(start.End())
		if err = enc.Flush(); err != nil {
			return moejs.Undefined(), err
		}
		payload := append([]byte(nil), body.Bytes()...)
		promise, settle := i.loop.NewPromise()
		i.workers.Add(1)
		go func() {
			defer i.workers.Done()
			result, err := i.xmlrpcRequest(target, payload)
			settle(func(rt *moejs.Runtime) (moejs.Value, error) {
				if err != nil {
					return moejs.Undefined(), err
				}
				return rt.FromGo(result)
			})
		}()
		return promise, nil
	})})
}
func (i *PluginInstance) xmlrpcRequest(target string, payload []byte) (any, error) {
	req, err := http.NewRequestWithContext(i.ctx, http.MethodPost, target, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/xml")
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 10 || !i.opts.Manifest.AllowsNetwork(r.URL.String()) {
			return errors.New("redirect not permitted")
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (16<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 16<<20 {
		return nil, errors.New("XML-RPC response too large")
	}
	var node xmlNode
	if err = xml.Unmarshal(data, &node); err != nil {
		return nil, err
	}
	if node.XMLName.Local != "methodResponse" {
		return nil, errors.New("invalid XML-RPC response")
	}
	if fault, ok := node.child("fault"); ok {
		v, _ := fault.child("value")
		x, e := decodeXMLValue(v, 0)
		if e != nil {
			return nil, e
		}
		return nil, fmt.Errorf("XML-RPC fault: %v", x)
	}
	params, ok := node.child("params")
	if !ok {
		return nil, errors.New("missing XML-RPC parameters")
	}
	param, ok := params.child("param")
	if !ok {
		return nil, errors.New("missing XML-RPC parameter")
	}
	v, ok := param.child("value")
	if !ok {
		return nil, errors.New("missing XML-RPC value")
	}
	return decodeXMLValue(v, 0)
}
