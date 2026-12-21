# SPDX-FileCopyrightText: 2026 AI4Work Project contributors
# SPDX-License-Identifier: MIT
FROM python:3.12-slim
RUN pip install --no-cache-dir kafka-python==3.0.13
WORKDIR /app
COPY convert.py bridge.py ./
USER nobody
EXPOSE 8080
CMD ["python", "-u", "bridge.py"]
