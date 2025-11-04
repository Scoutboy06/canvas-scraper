#!/usr/bin/env python3

import os
import json

from dotenv import load_dotenv
from canvasapi import Canvas

load_dotenv()
TOKEN = os.getenv('CANVAS_TOKEN')
URL = os.getenv('CANVAS_URL')

if not TOKEN or not URL:
    raise ValueError("CANVAS_TOKEN and CANVAS_URL must be set in the environment variables.")
  
canvas = Canvas(URL, TOKEN)
courses = canvas.get_courses()

if courses is None:
    raise ValueError("Failed to retrieve courses from Canvas.")

data = []
for course in courses:
    data.append(course.__dict__)
    
with open("courses.json", "w", encoding="utf-8") as f:
    json.dump(data, f, default=str, indent=4)
