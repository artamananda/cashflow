.PHONY: run build test db check

build:          ## build binary tunggal ./cashflow
	go build -o cashflow .

run: build      ## jalankan di http://127.0.0.1:8080
	./cashflow

test:
	go test ./...

db:             ## buat database Postgres "cashflow"
	createdb cashflow || true

check:          ## cek hasil parse PDF tanpa menyimpan: make check F="file1.pdf file2.pdf"
	go run ./cmd/parsecheck $(F)
