package schema

import (
	"regexp"
	"strings"
)

var (
	prismaBlock = regexp.MustCompile(`(?ms)^\s*(model|enum)\s+(\w+)\s*\{(.*?)^\s*\}`)
	prismaRel   = regexp.MustCompile(`@relation\([^)]*fields:\s*\[(\w+)\]`)
	prismaMap   = regexp.MustCompile(`@@?map\("([^"]+)"\)`)
	prismaDef   = regexp.MustCompile(`@default\(((?:[^()]|\([^)]*\))*)\)`)
	prismaType  = map[string]string{"String": "text", "Int": "integer", "BigInt": "bigint", "Float": "real", "Decimal": "decimal", "Boolean": "boolean", "DateTime": "datetime", "Json": "json", "Bytes": "blob"}
)

// Prisma reads the models of a schema.prisma.
func Prisma(src string) *Schema {
	s := &Schema{enums: map[string][]string{}}
	src = regexp.MustCompile(`(?m)//.*$`).ReplaceAllString(src, "")
	blocks := prismaBlock.FindAllStringSubmatch(src, -1)
	name := map[string]string{}
	for _, b := range blocks {
		if name[b[2]] = b[2]; b[1] == "enum" {
			s.enums[strings.ToLower(b[2])] = strings.Fields(b[3])
		} else {
			for _, l := range strings.Split(b[3], "\n") {
				if m := prismaMap.FindStringSubmatch(l); m != nil && strings.HasPrefix(strings.TrimSpace(l), "@@") {
					name[b[2]] = m[1]
				}
			}
		}
	}
	for _, b := range blocks {
		if b[1] != "model" {
			continue
		}
		t := &Table{Name: name[b[2]], Rows: -1, Columns: []*Column{}}
		type rel struct{ field, to string }
		var rels []rel
		cols := map[string]*Column{}
		for _, l := range strings.Split(b[3], "\n") {
			f := strings.Fields(l)
			if len(f) < 2 || strings.HasPrefix(f[0], "@") {
				continue
			}
			ty := strings.TrimSuffix(strings.TrimSuffix(f[1], "?"), "[]")
			if m := prismaRel.FindStringSubmatch(l); m != nil {
				rels = append(rels, rel{m[1], name[ty]})
				continue
			}
			plain, ok := prismaType[ty]
			if _, enum := s.enums[strings.ToLower(ty)]; !ok && !enum {
				continue // the other side of a relation
			}
			if !ok {
				plain = strings.ToLower(ty)
			}
			c := &Column{Name: f[0], Type: plain, Need: !strings.HasSuffix(f[1], "?") && !strings.HasSuffix(f[1], "[]"), Key: strings.Contains(l, "@id"), Unique: strings.Contains(l, "@unique")}
			if strings.HasSuffix(f[1], "[]") {
				c.Type += "[]"
			}
			if m := prismaDef.FindStringSubmatch(l); m != nil {
				c.Default = m[1]
			}
			if m := prismaMap.FindStringSubmatch(l); m != nil {
				c.Name = m[1]
			}
			cols[f[0]] = c
			t.Columns = append(t.Columns, c)
		}
		for _, r := range rels {
			if c := cols[r.field]; c != nil && r.to != "" {
				c.To = &Ref{Table: r.to}
			}
		}
		for _, c := range t.Columns {
			c.Kind = s.kind(c)
		}
		s.Tables = append(s.Tables, t)
	}
	s.guess()
	s.sort()
	return s
}
