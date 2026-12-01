import json, re, sys
d = json.load(open(sys.argv[1]))
def srt(x):
    if isinstance(x, dict): return {k: srt(x[k]) for k in sorted(x)}
    if isinstance(x, list): return [srt(i) for i in x]
    return x
s = json.dumps(srt(d), indent=1)
s = re.sub(r'[^ "]*/packages/coding-agent/', 'ROOT/packages/coding-agent/', s)
print(s)
