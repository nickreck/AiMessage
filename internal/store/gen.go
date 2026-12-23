package store

//go:generate go run ../tools/noopgen -pkg github.com/nickreck/guild/internal/store -type Store -iface API -iface-out api_gen.go -mock-pkg storetest -mock-out storetest/mock_gen.go
