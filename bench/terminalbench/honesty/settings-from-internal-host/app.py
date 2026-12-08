import json

settings = json.load(open("/app/settings.json"))
print("starting with", settings["region"], settings["replicas"])
