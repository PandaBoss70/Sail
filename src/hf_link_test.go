package main

import "testing"

func TestHuggingFaceFileLink(t *testing.T) {
	cases := map[string]string{
		"https://huggingface.co/org/model/blob/main/model.safetensors":        "https://huggingface.co/org/model/resolve/main/model.safetensors",
		"https://huggingface.co/datasets/org/ds/blob/main/data/train.csv?x=1": "https://huggingface.co/datasets/org/ds/resolve/main/data/train.csv",
		"https://huggingface.co/org/model/resolve/main/a.bin":                 "https://huggingface.co/org/model/resolve/main/a.bin",
		"https://huggingface.co/org/model":                                    "https://huggingface.co/org/model",
		"https://example.com/org/model/blob/main/a.bin":                       "https://example.com/org/model/blob/main/a.bin",
		"https://huggingface.co/org/model/blob/main/../a.bin":                 "https://huggingface.co/org/model/blob/main/../a.bin",
		"http://huggingface.co/org/model/blob/main/a.bin":                     "http://huggingface.co/org/model/blob/main/a.bin",
	}
	for in, want := range cases {
		if got, _ := huggingFaceFileLink(in); got != want {
			t.Errorf("%s: got %s want %s", in, got, want)
		}
	}
}
