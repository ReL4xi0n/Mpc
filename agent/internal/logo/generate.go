package logo

// Regenerates the committed logo files and the exe's icon resource.
//go:generate go run ../../cmd/logogen ../../..
//go:generate go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64 --in ../../winres/winres.json --out ../../cmd/mpc/rsrc
