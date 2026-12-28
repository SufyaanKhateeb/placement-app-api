package jobs

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const dashboardRowLimit = 500

var (
	dashboardToken  = regexp.MustCompile(`^(?:[[:space:]]+|[A-Za-z_][A-Za-z_0-9]*|[0-9]+(?:\.[0-9]+)?|'(?:[^']|'')*'|<=|>=|<>|!=|[(),.;+*/<>=-])`)
	dashboardName   = regexp.MustCompile(`^[a-z_][a-z_0-9]{0,62}$`)
	dashboardNumber = regexp.MustCompile(`^[0-9]{1,15}(?:\.[0-9]{1,15})?$`)
)

type dashboardQuery struct {
	sql     string
	args    []any
	columns []string
}

type dashboardExpression struct {
	sql, label, kind string
	aggregate        bool
	columns          []string
}

type dashboardParser struct {
	tokens []string
	source dashboardSource
	args   []any
}

func compileDashboardQuery(input string, batch int) (dashboardQuery, error) {
	tokens, err := dashboardTokens(input)
	if err != nil {
		return dashboardQuery{}, err
	}
	from := slices.Index(tokens, "from")
	if len(tokens) < 6 || tokens[0] != "select" || from < 2 || len(tokens) < from+4 || tokens[from+2] != "." {
		return dashboardQuery{}, errors.New("use SELECT columns FROM analytics.dataset")
	}
	name := tokens[from+1] + "." + tokens[from+3]
	source, ok := dashboardSources[name]
	if !ok {
		return dashboardQuery{}, errors.New("choose a dataset from the analytics schema")
	}
	p := dashboardParser{source: source, tokens: tokens[1:from]}
	if name == "analytics.placement_summary" {
		p.args = append(p.args, batch)
	}
	expressions, err := p.projections()
	if err != nil {
		return dashboardQuery{}, err
	}
	p.tokens = tokens[from+4:]
	where, err := p.filters()
	if err != nil {
		return dashboardQuery{}, err
	}
	group, err := p.groups()
	if err != nil {
		return dashboardQuery{}, err
	}
	aggregated := len(group) != 0 || slices.ContainsFunc(expressions, func(e dashboardExpression) bool { return e.aggregate })
	columns := make([]string, 0, len(expressions))
	fields := make([]string, 0, len(expressions))
	for i, expression := range expressions {
		if aggregated {
			for _, column := range expression.columns {
				if !slices.Contains(group, column) {
					return dashboardQuery{}, fmt.Errorf("add %s to GROUP BY or use an aggregate function", column)
				}
			}
		}
		label := expression.label
		if label == "" {
			label = fmt.Sprintf("expression_%d", i+1)
		}
		if slices.Contains(columns, label) {
			return dashboardQuery{}, fmt.Errorf("use a unique alias for %s", label)
		}
		columns = append(columns, label)
		kind := "text"
		if expression.kind == "numeric" {
			kind = "double precision"
		}
		fields = append(fields, "("+expression.sql+")::"+kind)
	}
	order, err := p.order(columns)
	if err != nil {
		return dashboardQuery{}, err
	}
	limit := dashboardRowLimit
	if p.take("limit") {
		limit, err = strconv.Atoi(p.next())
		if err != nil || limit < 1 || limit > dashboardRowLimit {
			return dashboardQuery{}, fmt.Errorf("LIMIT must be between 1 and %d", dashboardRowLimit)
		}
	}
	p.take(";")
	if len(p.tokens) != 0 {
		return dashboardQuery{}, errors.New("unexpected SQL clause")
	}
	if len(group) > 0 {
		where += " GROUP BY " + strings.Join(group, ", ")
	}
	query := "SELECT " + strings.Join(fields, ", ") + " FROM (" + source.query + ") analytics_rows" +
		where + order + " LIMIT " + strconv.Itoa(limit)
	return dashboardQuery{sql: query, args: p.args, columns: columns}, nil
}

func dashboardTokens(input string) ([]string, error) {
	if len(input) > 8192 || strings.ContainsRune(input, 0) {
		return nil, errors.New("analytics query is too long or contains an invalid character")
	}
	var tokens []string
	for input != "" {
		idx := dashboardToken.FindStringIndex(input)
		if idx == nil {
			return nil, errors.New("unsupported syntax in analytics query")
		}
		token := input[:idx[1]]
		input = input[idx[1]:]
		if strings.TrimSpace(token) != "" {
			if token[0] != '\'' {
				token = strings.ToLower(token)
			}
			tokens = append(tokens, token)
			if len(tokens) > 512 {
				return nil, errors.New("analytics query is too complex")
			}
		}
	}
	return tokens, nil
}

func (p *dashboardParser) peek() string {
	if len(p.tokens) > 0 {
		return p.tokens[0]
	}
	return ""
}

func (p *dashboardParser) next() string {
	token := p.peek()
	if len(p.tokens) != 0 {
		p.tokens = p.tokens[1:]
	}
	return token
}

func (p *dashboardParser) take(token string) bool {
	if p.peek() != token {
		return false
	}
	p.next()
	return true
}

func (p *dashboardParser) bind(value, kind string) string {
	p.args = append(p.args, value)
	return "$" + strconv.Itoa(len(p.args)) + "::text::" + kind
}

func (p *dashboardParser) projections() ([]dashboardExpression, error) {
	if len(p.tokens) == 1 && p.take("*") {
		var expressions []dashboardExpression
		for _, column := range append(append([]string{}, p.source.textColumns...), p.source.numericColumns...) {
			kind, _ := p.source.columnType(column)
			expressions = append(expressions, dashboardExpression{
				sql: column, label: column, kind: kind, columns: []string{column},
			})
		}
		return expressions, nil
	}
	var expressions []dashboardExpression
	for {
		expression, err := p.expression(0)
		if err != nil {
			return nil, err
		}
		if p.take("as") {
			expression.label = p.next()
			if !dashboardName.MatchString(expression.label) {
				return nil, errors.New("AS requires a column alias")
			}
		}
		expressions = append(expressions, expression)
		if !p.take(",") {
			if len(p.tokens) != 0 {
				return nil, errors.New("expected a comma between selected columns")
			}
			return expressions, nil
		}
	}
}

func (p *dashboardParser) expression(precedence int) (dashboardExpression, error) {
	left, err := p.value()
	if err != nil {
		return dashboardExpression{}, err
	}
	for {
		op := p.peek()
		level := 0
		switch op {
		case "+", "-":
			level = 1
		case "*", "/":
			level = 2
		}
		if level <= precedence {
			return left, nil
		}
		p.next()
		right, err := p.expression(level)
		if err != nil {
			return dashboardExpression{}, err
		}
		if left.kind != "numeric" || right.kind != "numeric" {
			return dashboardExpression{}, errors.New("arithmetic requires numeric values")
		}
		rightSQL := right.sql
		if op == "/" {
			rightSQL = "NULLIF(" + rightSQL + ",0)"
		}
		left = dashboardExpression{
			sql: "(" + left.sql + op + rightSQL + ")", kind: "numeric",
			aggregate: left.aggregate || right.aggregate, columns: append(left.columns, right.columns...),
		}
	}
}

func (p *dashboardParser) value() (dashboardExpression, error) {
	token := p.next()
	if token == "(" {
		expression, err := p.expression(0)
		if err != nil {
			return dashboardExpression{}, err
		}
		if !p.take(")") {
			return dashboardExpression{}, errors.New("expected a closing parenthesis")
		}
		return expression, nil
	}
	if dashboardNumber.MatchString(token) {
		return dashboardExpression{sql: p.bind(token, "numeric"), kind: "numeric"}, nil
	}
	if p.take("(") {
		option := p.next()
		switch token {
		case "count":
			if option != "*" {
				if _, ok := p.source.columnType(option); !ok {
					return dashboardExpression{}, errors.New("COUNT requires * or a dataset column")
				}
			}
		case "sum", "avg", "min", "max":
			kind, ok := p.source.columnType(option)
			if !ok || kind != "numeric" {
				return dashboardExpression{}, errors.New("SUM, AVG, MIN and MAX require a numeric column")
			}
		default:
			return dashboardExpression{}, errors.New("supported functions are COUNT, SUM, AVG, MIN and MAX")
		}
		if !p.take(")") {
			return dashboardExpression{}, errors.New("expected a closing parenthesis after the aggregate column")
		}
		label := token
		if option != "*" {
			label += "_" + option
		}
		return dashboardExpression{
			sql: token + "(" + option + ")::numeric", label: label, kind: "numeric", aggregate: true,
		}, nil
	}
	if kind, ok := p.source.columnType(token); ok {
		return dashboardExpression{
			sql: token + "::" + kind, label: token, kind: kind, columns: []string{token},
		}, nil
	}
	return dashboardExpression{}, errors.New("select columns or aggregate functions from the analytics schema")
}

func (p *dashboardParser) filters() (string, error) {
	if !p.take("where") {
		return "", nil
	}
	var filters []string
	for {
		column := p.next()
		kind, ok := p.source.columnType(column)
		if !ok {
			return "", errors.New("WHERE requires an analytics column")
		}
		op := p.next()
		switch op {
		case "is":
			nullTest := " IS NULL"
			if p.take("not") {
				nullTest = " IS NOT NULL"
			}
			if !p.take("null") {
				return "", errors.New("expected IS NULL or IS NOT NULL")
			}
			filters = append(filters, column+nullTest)
		case "=", "<>", "!=", "<", "<=", ">", ">=":
			value := p.next()
			if kind == "numeric" {
				if p.peek() != "" && value == "-" {
					value += p.next()
				}
				if !dashboardNumber.MatchString(strings.TrimPrefix(value, "-")) {
					return "", errors.New("numeric columns require a numeric comparison value")
				}
			} else {
				if len(value) < 2 || value[0] != '\'' {
					return "", errors.New("text columns require a single-quoted comparison value")
				}
				value = strings.ReplaceAll(value[1:len(value)-1], "''", "'")
			}
			filters = append(filters, column+op+p.bind(value, kind))
		default:
			return "", errors.New("WHERE requires a comparison operator")
		}
		if !p.take("and") {
			return " WHERE " + strings.Join(filters, " AND "), nil
		}
	}
}

func (p *dashboardParser) groups() ([]string, error) {
	if !p.take("group") {
		return nil, nil
	}
	if !p.take("by") {
		return nil, errors.New("expected GROUP BY")
	}
	var columns []string
	for {
		column := p.next()
		if _, ok := p.source.columnType(column); !ok {
			return nil, errors.New("GROUP BY requires analytics columns")
		}
		if !slices.Contains(columns, column) {
			columns = append(columns, column)
		}
		if !p.take(",") {
			return columns, nil
		}
	}
}

func (p *dashboardParser) order(columns []string) (string, error) {
	if !p.take("order") {
		return "", nil
	}
	if !p.take("by") {
		return "", errors.New("expected ORDER BY")
	}
	var orders []string
	for {
		name := p.next()
		position := slices.Index(columns, name) + 1
		if position == 0 {
			position, _ = strconv.Atoi(name)
		}
		if position < 1 || position > len(columns) {
			return "", errors.New("ORDER BY requires a selected column, alias or position")
		}
		order := strconv.Itoa(position)
		if p.take("desc") {
			order += " DESC NULLS LAST"
		} else if p.take("asc") {
			order += " ASC"
		}
		orders = append(orders, order)
		if !p.take(",") {
			return " ORDER BY " + strings.Join(orders, ", "), nil
		}
	}
}
