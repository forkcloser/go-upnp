package upnp

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// Device is a device as its description gives it: a root device, or one
// embedded in another.
type Device struct {
	// UDN is who it is: "uuid:" and a UUID, the same wherever the device
	// is and whatever its address.
	UDN string
	// Type is its type: "urn:schemas-upnp-org:device:MediaRenderer:1".
	Type string
	// What it says of itself, for a person to read.
	FriendlyName     string
	Manufacturer     string
	ManufacturerURL  string
	ModelName        string
	ModelNumber      string
	ModelDescription string
	ModelURL         string
	SerialNumber     string
	UPC              string
	// PresentationURL is a page for a person's browser, made absolute.
	// Nothing here asks for it, and it may be anywhere.
	PresentationURL string
	// Icons is its pictures, each URL on the device.
	Icons []Icon
	// Services is its own services, each URL absolute and on the device.
	Services []Service
	// Devices is the devices embedded in it.
	Devices []Device

	// source is the description that was read, from the start of the
	// device's own element, and scope the elements open there, which
	// declare the namespaces in force.
	source []byte
	scope  *opened
}

// Icon is one picture of a device.
type Icon struct {
	// MIME is its media type: "image/png".
	MIME string
	// Width, Height and Depth are in pixels and bits a pixel; zero when
	// the device gave none.
	Width  int
	Height int
	Depth  int
	// URL is where it is, on the device.
	URL string
}

// Service is one service of a device: what it is and where it is asked.
// It is plain data: a description gives it, or a program that knows
// where its device's services are writes it.
type Service struct {
	// Type is its type: "urn:schemas-upnp-org:service:AVTransport:1".
	Type string
	// ID is its name in the device: "urn:upnp-org:serviceId:AVTransport".
	ID string
	// Control is the URL its actions are posted to.
	Control string
	// Events is the URL subscriptions to it go to. Empty: it has no
	// events.
	Events string
	// SCPD is the URL of its own description.
	SCPD string
}

// Describe reads the description of the root device at location, and of
// every device embedded in it. location is what the device advertises,
// or what its maker documents.
//
// The URLs of a device's services, icons and presentation are made
// absolute: against the URLBase the device gives when that is on
// location's host, and otherwise against where the description was
// read, which is location, or where on its host the device sent a
// client that follows redirects. ManufacturerURL and ModelURL, the
// maker's own web sites, are handed on as written. A service's and an
// icon's URL then has to be on location's host, whatever the port: a
// description that points anywhere else is refused whole, with
// ErrAnswer, so that nothing a device writes sends a request to
// another host. What a device answers with a redirect is the
// client's to refuse: the package's comment says which client to pass.
// A description may have sixteen levels of devices, the root device
// being the first.
func Describe(ctx context.Context, client Doer, location string) (*Device, error) {
	home, err := absolute(location)
	if err != nil {
		return nil, err
	}

	document, home, err := get(ctx, client, home)
	if err != nil {
		return nil, err
	}

	elements, err := places(document)
	if err != nil {
		return nil, fmt.Errorf("the description at %s: %w", location, err)
	}

	var root struct {
		XMLName xml.Name    `xml:"root"`
		URLBase string      `xml:"urlbase"`
		Devices []xmlDevice `xml:"device"`
	}

	if err = parse(document, &root); err != nil {
		return nil, fmt.Errorf("the description at %s: %w", location, err)
	}

	if len(root.Devices) != 1 || strings.TrimSpace(root.Devices[0].UDN) == "" {
		return nil, fmt.Errorf("%w: %s is not the description of one root device", ErrAnswer, location)
	}

	from := resolver{home: home, base: home}

	if base, baseErr := absolute(strings.TrimSpace(root.URLBase)); baseErr == nil && from.on(base) {
		from.base = base
	}

	device, err := root.Devices[0].device(from, &elements)
	if err != nil {
		return nil, fmt.Errorf("the description at %s: %w", location, err)
	}

	return &device, nil
}

// Decode reads the device's own element of its description into a value,
// as encoding/xml's Unmarshal does: how a maker's elements, which the
// standard does not name, are read. Names are matched as the device
// wrote them.
//
// A device that takes from the description above it namespaces longer
// than it is itself, which none is known to, is read all the same, but
// not given as it was written: Decode returns an ErrAnswer for a value
// whose type shows a field tagged innerxml that encoding/xml would
// fill. One the type does not show, behind an unmarshaler of the
// value's own or an interface, stays empty, or has encoding/xml panic:
// for such a device alone that panic is returned as an ErrAnswer, and
// so is one of the value's own unmarshaler, which cannot be told from
// it.
func (d *Device) Decode(into any) error {
	if d.source == nil {
		return fmt.Errorf("%w: a device no description was read for", ErrInvalid)
	}

	// The element is read inside one that declares what the description
	// declares above it and the device uses: a name's namespace is part
	// of the name, and a maker's library tells its elements from
	// another's by it. Reading stops at the element's end, whatever
	// follows it.
	using, size, err := used(d.source)
	if err != nil {
		return fmt.Errorf("%w: the device is not in its description: %w", ErrAnswer, err)
	}

	scope, taken := d.scope.declaring(using), 0
	for _, declared := range scope.Attr {
		taken += len(declared.Value)
	}

	// Written out and read again, a namespace costs its length each time
	// a device is read: one longer than the device is handed over as it
	// is, with the device's own element as it was read, which has
	// reading every device cost what the description does. No bytes are
	// read then, and none can be kept.
	if taken <= size+spare {
		reading := xml.NewDecoder(io.MultiReader(strings.NewReader(written(scope)), bytes.NewReader(d.source)))
		reading.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }

		return within(reading, into, false)
	}

	if keepsWritten(reflect.TypeOf(into), map[reflect.Type]bool{}) {
		return fmt.Errorf(
			"%w: the device's element is not given as it was written: it takes namespaces of %d bytes from above",
			ErrAnswer, taken,
		)
	}

	return within(xml.NewTokenDecoder(&own{reading: decoder(d.source), scope: scope}), into, true)
}

// spare is how much longer than a device the namespaces it takes from
// above may be and still be written out for it.
const spare = 512

// within reads into a value the element inside the one that declares.
// From tokens, where no bytes are read, a value that keeps what was
// written is one encoding/xml may panic on, and an unmarshaler of the
// value's own may hide one: the panic is taken there, and nowhere else.
func within(reading *xml.Decoder, into any, tokens bool) (err error) {
	if _, err = child(reading); err != nil {
		return fmt.Errorf("%w: the device is not in its description: %w", ErrAnswer, err)
	}

	element, err := child(reading)
	if err != nil || element == nil {
		return fmt.Errorf("%w: the device is not in its description", ErrAnswer)
	}

	if tokens {
		defer func() {
			if recover() != nil {
				err = fmt.Errorf("%w: the device's element is not given as it was written", ErrAnswer)
			}
		}()
	}

	if err = reading.DecodeElement(into, element); err != nil {
		return fmt.Errorf("decoding the device's description: %w", err)
	}

	return nil
}

// written is the start of an element as it is written.
func written(start xml.StartElement) string {
	var text bytes.Buffer

	text.WriteString("<" + start.Name.Local)

	for _, attribute := range start.Attr {
		name := attribute.Name.Local
		if attribute.Name.Space != "" {
			name = attribute.Name.Space + ":" + name
		}

		text.WriteString(" " + name + `="`)
		_ = xml.EscapeText(&text, []byte(attribute.Value))
		text.WriteString(`"`)
	}

	text.WriteString(">")

	return text.String()
}

// keepsWritten says whether a value of a type keeps an element as it
// was written: a field tagged innerxml that encoding/xml fills, in it
// or in what it holds.
func keepsWritten(kind reflect.Type, seen map[reflect.Type]bool) bool {
	for kind != nil && slices.Contains([]reflect.Kind{reflect.Pointer, reflect.Slice, reflect.Array}, kind.Kind()) {
		kind = kind.Elem()
	}

	if kind == nil || kind.Kind() != reflect.Struct || seen[kind] {
		return false
	}

	seen[kind] = true

	for field := range kind.Fields() {
		if !field.IsExported() && !field.Anonymous || field.Tag.Get("xml") == "-" {
			continue
		}

		_, options, _ := strings.Cut(field.Tag.Get("xml"), ",")

		if slices.Contains(strings.Split(options, ","), "innerxml") || keepsWritten(field.Type, seen) {
			return true
		}
	}

	return false
}

// scopeName is the element a device's own is read inside, and xmlns the
// attribute that declares a namespace.
const (
	scopeName = "scope"
	xmlns     = "xmlns"
)

// All is the device, and every device embedded in it or below, in the
// order the description writes them.
func (d *Device) All() iter.Seq[*Device] {
	return func(yield func(*Device) bool) { d.each(yield) }
}

// Service is the first service of that type in the device or below it,
// at that version or a later one, which serves for it; or the one of
// that ID.
func (d *Device) Service(kind string) (Service, bool) {
	for device := range d.All() {
		for _, service := range device.Services {
			if matches(service.Type, kind) || service.ID == kind {
				return service, true
			}
		}
	}

	return Service{}, false
}

func (d *Device) each(yield func(*Device) bool) bool {
	if !yield(d) {
		return false
	}

	for index := range d.Devices {
		if !d.Devices[index].each(yield) {
			return false
		}
	}

	return true
}

// maxNesting is how many levels of devices a description may have, the
// root device being the first. The standard gives no bound and no
// device is known past three: without one, reading each device of a
// description costs the square of its depth.
const maxNesting = 16

// place is where a device is in its description: the description from
// the start of the device's own element, and the elements open there.
type place struct {
	element []byte
	scope   *opened
}

// places is where each device of a description is in it, in the order
// the devices are written: the order encoding/xml fills them in.
func places(document []byte) ([]place, error) {
	var (
		reading = decoder(document)
		within  path
		found   []place
	)

	for {
		start := int(reading.InputOffset())

		token, err := reading.Token()
		if err != nil {
			// The end, or what parse will say of it.
			return found, nil //nolint:nilerr // see above
		}

		switch element := token.(type) {
		case xml.StartElement:
			if !within.enter(element) {
				continue
			}

			if within.devices > maxNesting {
				return nil, fmt.Errorf("%w: more than %d levels of devices", ErrAnswer, maxNesting)
			}

			// The open elements as they are, shared by every device under
			// them: what they declare is written out when a device is
			// decoded, not once a device here, which costs a description of
			// many devices under a long declaration the product of the two.
			found = append(found, place{element: document[start:], scope: within.top})
		case xml.EndElement:
			within.leave()

			// The description is its first element, which is all parse
			// reads: what follows it has no devices of it.
			if within.depth == 0 {
				return found, nil
			}
		}
	}
}

// path is the elements open at a place in a description, by name, and
// whether each is one of the description's devices: the root's, or one
// in a device's list. An element a maker calls device anywhere else is
// none.
type path struct {
	// top is the last element opened, depth how many are open, and
	// devices how many of those are devices.
	top     *opened
	depth   int
	devices int
}

// opened is an element open at a place in a description, and the one it
// is in. It is not changed once made: the devices under it keep it.
type opened struct {
	name   string
	device bool
	// declared is the namespaces the element declares, by prefix, the
	// one of names with no prefix under none.
	declared map[string]string
	within   *opened
}

// enter opens an element, and says whether it is one of the devices.
func (p *path) enter(element xml.StartElement) bool {
	name := strings.ToLower(element.Name.Local)

	// The root's own, or one in a list that is in a device.
	device := name == "device" &&
		(p.depth == 1 || p.depth > 1 && p.top.name == "devicelist" && p.top.within.device)

	entered := &opened{name: name, device: device, within: p.top}

	for _, attribute := range element.Attr {
		if prefix, declares := declaration(attribute); declares {
			if entered.declared == nil {
				entered.declared = map[string]string{}
			}

			entered.declared[prefix] = attribute.Value
		}
	}

	p.top = entered
	p.depth++

	if device {
		p.devices++
	}

	return device
}

// declaration is the prefix an attribute declares a namespace for, none
// for the namespace of names with no prefix, when it declares one.
func declaration(attribute xml.Attr) (string, bool) {
	switch {
	case attribute.Name.Space == xmlns:
		return attribute.Name.Local, true
	case attribute.Name.Space == "" && attribute.Name.Local == xmlns:
		return "", true
	default:
		return "", false
	}
}

// declaring is the start of an element that declares, of those prefixes,
// the ones an element or one it is in declares, each as the nearest
// declares it.
func (o *opened) declaring(prefixes []string) xml.StartElement {
	start := xml.StartElement{Name: xml.Name{Local: scopeName}}

	for _, prefix := range prefixes {
		for element := o; element != nil; element = element.within {
			space, declared := element.declared[prefix]
			if !declared {
				continue
			}

			name := xml.Name{Space: xmlns, Local: prefix}
			if prefix == "" {
				name = xml.Name{Local: xmlns}
			}

			start.Attr = append(start.Attr, xml.Attr{Name: name, Value: space})

			break
		}
	}

	return start
}

// used is the prefixes a device's own element uses and does not declare
// itself, none among them when it has a name with no prefix where it
// declares no namespace for such: what it takes from the elements it is
// in. And how many bytes the element is.
func used(source []byte) ([]string, int, error) {
	reading, using := decoder(source), uses{taken: map[string]bool{"xml": true}, declared: map[string]int{}}

	for {
		token, err := reading.RawToken()
		if err != nil {
			return nil, 0, fmt.Errorf("%w", err)
		}

		switch element := token.(type) {
		case xml.StartElement:
			using.start(element)
		case xml.EndElement:
			if len(using.open) == 0 {
				return nil, 0, fmt.Errorf("%w: an element ends that did not start", ErrAnswer)
			}

			if using.end() {
				return using.found, int(reading.InputOffset()), nil
			}
		}
	}
}

// uses is the prefixes found so far, as an element is read.
type uses struct {
	found []string
	// taken is the prefixes that are found or need no declaration.
	taken map[string]bool
	// declared counts, for each prefix, the open elements that declare
	// it, and open is what each open element declares.
	declared map[string]int
	open     [][]string
}

// start opens an element: what it declares is its own from here to its
// end, and what it uses of the rest is found.
func (u *uses) start(element xml.StartElement) {
	var own []string

	names := []string{element.Name.Space}

	for _, attribute := range element.Attr {
		if prefix, declares := declaration(attribute); declares {
			own = append(own, prefix)
			u.declared[prefix]++
		} else if attribute.Name.Space != "" {
			names = append(names, attribute.Name.Space)
		}
	}

	u.open = append(u.open, own)

	for _, prefix := range names {
		if u.declared[prefix] == 0 && !u.taken[prefix] {
			u.taken[prefix] = true
			u.found = append(u.found, prefix)
		}
	}
}

// end closes the last element opened, and says whether it was the
// first.
func (u *uses) end() bool {
	last := len(u.open) - 1

	for _, prefix := range u.open[last] {
		u.declared[prefix]--
	}

	u.open = u.open[:last]

	return last == 0
}

// own reads a device's own element as it was written, inside an element
// that declares what it takes from the elements it is in.
type own struct {
	reading *xml.Decoder
	scope   xml.StartElement
	// depth is how many of the device's elements are open, and stage
	// where the reading is: before the element that declares, in the
	// device's own, after it, and past the end.
	depth int
	stage int
}

// Token is the next of them: the names as written, for the decoder that
// reads them to give their namespaces.
func (o *own) Token() (xml.Token, error) {
	switch o.stage {
	case 0:
		o.stage++

		return o.scope, nil
	case 1:
	case 2:
		o.stage++

		return o.scope.End(), nil
	default:
		return nil, io.EOF
	}

	token, err := o.reading.RawToken()
	if err != nil {
		return nil, fmt.Errorf("%w", err)
	}

	switch token.(type) {
	case xml.StartElement:
		o.depth++
	case xml.EndElement:
		o.depth--

		if o.depth == 0 {
			o.stage++
		}
	}

	return token, nil
}

// leave closes the last element opened.
func (p *path) leave() {
	if p.top == nil {
		return
	}

	if p.top.device {
		p.devices--
	}

	p.top = p.top.within
	p.depth--
}

// resolver makes the URLs of a description absolute, and holds them to
// the device.
type resolver struct {
	// home is where the description was read, and base what its URLs are
	// relative to.
	home *url.URL
	base *url.URL
}

// on says whether a URL is on the device: the host the description was
// read from, whatever the port.
func (r resolver) on(target *url.URL) bool {
	return (target.Scheme == "http" || target.Scheme == "https") && sameHost(target.Hostname(), r.home.Hostname())
}

// anywhere is a URL of the description, absolute. One that is no URL is
// none.
func (r resolver) anywhere(raw string) string {
	reference, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || strings.TrimSpace(raw) == "" {
		return ""
	}

	return r.base.ResolveReference(reference).String()
}

// within is a URL of the description that the device is asked at,
// absolute: one that leaves the device is an error. An empty one stays
// empty.
func (r resolver) within(what, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}

	reference, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %s is no URL: %w", ErrAnswer, what, err)
	}

	resolved := r.base.ResolveReference(reference)
	if !r.on(resolved) {
		return "", fmt.Errorf("%w: %s is at %s, which is not the device", ErrAnswer, what, resolved.Host)
	}

	return resolved.String(), nil
}

// A description as it is read, its names in lower case.
type (
	xmlDevice struct {
		UDN              string       `xml:"udn"`
		Type             string       `xml:"devicetype"`
		FriendlyName     string       `xml:"friendlyname"`
		Manufacturer     string       `xml:"manufacturer"`
		ManufacturerURL  string       `xml:"manufacturerurl"`
		ModelName        string       `xml:"modelname"`
		ModelNumber      string       `xml:"modelnumber"`
		ModelDescription string       `xml:"modeldescription"`
		ModelURL         string       `xml:"modelurl"`
		SerialNumber     string       `xml:"serialnumber"`
		UPC              string       `xml:"upc"`
		PresentationURL  string       `xml:"presentationurl"`
		Icons            []xmlIcon    `xml:"iconlist>icon"`
		Services         []xmlService `xml:"servicelist>service"`
		Devices          []xmlDevice  `xml:"devicelist>device"`
	}
	xmlIcon struct {
		MIME   string `xml:"mimetype"`
		Width  string `xml:"width"`
		Height string `xml:"height"`
		Depth  string `xml:"depth"`
		URL    string `xml:"url"`
	}
	xmlService struct {
		Type    string `xml:"servicetype"`
		ID      string `xml:"serviceid"`
		Control string `xml:"controlurl"`
		Events  string `xml:"eventsuburl"`
		SCPD    string `xml:"scpdurl"`
	}
)

// device is what was read as a Device, its URLs absolute, itself and
// those embedded in it each given its own element, the next of those
// that are left.
func (x *xmlDevice) device(from resolver, elements *[]place) (Device, error) {
	if len(*elements) == 0 {
		return Device{}, fmt.Errorf("%w: a device that is not where the description's devices are", ErrAnswer)
	}

	text := strings.TrimSpace
	own := (*elements)[0]
	*elements = (*elements)[1:]

	device := Device{
		UDN: text(x.UDN), Type: text(x.Type), FriendlyName: text(x.FriendlyName),
		Manufacturer: text(x.Manufacturer), ManufacturerURL: text(x.ManufacturerURL),
		ModelName: text(x.ModelName), ModelNumber: text(x.ModelNumber),
		ModelDescription: text(x.ModelDescription), ModelURL: text(x.ModelURL),
		SerialNumber: text(x.SerialNumber), UPC: text(x.UPC),
		PresentationURL: from.anywhere(x.PresentationURL),
		source:          own.element, scope: own.scope,
	}

	for _, icon := range x.Icons {
		where, err := from.within("an icon of "+device.UDN, icon.URL)
		if err != nil {
			return Device{}, err
		}

		device.Icons = append(device.Icons, Icon{
			MIME: text(icon.MIME), Width: number(icon.Width), Height: number(icon.Height), Depth: number(icon.Depth),
			URL: where,
		})
	}

	for _, service := range x.Services {
		made, err := service.service(from)
		if err != nil {
			return Device{}, err
		}

		device.Services = append(device.Services, made)
	}

	for position := range x.Devices {
		embedded, err := x.Devices[position].device(from, elements)
		if err != nil {
			return Device{}, err
		}

		device.Devices = append(device.Devices, embedded)
	}

	return device, nil
}

func (x xmlService) service(from resolver) (Service, error) {
	service := Service{Type: strings.TrimSpace(x.Type), ID: strings.TrimSpace(x.ID)}

	var failed error

	for _, one := range []struct {
		into *string
		what string
		raw  string
	}{
		{&service.Control, "the control URL", x.Control},
		{&service.Events, "the events URL", x.Events},
		{&service.SCPD, "the description URL", x.SCPD},
	} {
		where, err := from.within(one.what+" of "+service.Type, one.raw)
		*one.into = where
		failed = errors.Join(failed, err)
	}

	return service, failed
}

// number is a count a description gives, or zero.
func number(raw string) int {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value < 0 {
		return 0
	}

	return value
}
